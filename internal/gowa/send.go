package gowa

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"wapit/internal/simulator"
	"wapit/internal/store"
)

const (
	maxFileSize  = 50_000_000
	maxVideoSize = 100_000_000
	maxImageSize = 20_000_000

	// timeoutFault outlasts any sensible client timeout.
	timeoutFault = 2 * time.Minute
)

// form is the body of a send request, whichever way it was encoded.
type form struct {
	fields map[string]any
	files  map[string]*multipart.FileHeader
}

func readForm(c *call, r *http.Request) (*form, error) {
	f := &form{fields: map[string]any{}, files: map[string]*multipart.FileHeader{}}
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	switch mediaType {
	case "multipart/form-data":
		if err := r.ParseMultipartForm(8 << 20); err != nil {
			return nil, errInvalidBody
		}
		f.addValues(r.MultipartForm.Value)
		logged := map[string]any{}
		for name, value := range f.fields {
			logged[name] = value
		}
		for name, files := range r.MultipartForm.File {
			f.files[name] = files[0]
			logged[name] = map[string]any{"file": files[0].Filename, "size": files[0].Size, "type": files[0].Header.Get("Content-Type")}
		}
		body, _ := json.Marshal(logged)
		c.body = string(body)
	case "application/x-www-form-urlencoded":
		if err := r.ParseForm(); err != nil {
			return nil, errInvalidBody
		}
		f.addValues(r.PostForm)
	default:
		if err := decode(r, &f.fields); err != nil {
			return nil, err
		}
	}

	return f, nil
}

func (f *form) addValues(values map[string][]string) {
	for name, value := range values {
		f.fields[name] = value[0]
		if len(value) > 1 {
			f.fields[name] = value
		}
	}
}

// text rejects JSON numbers and the like, as GoWA does for its string fields.
func (f *form) text(name string) (string, error) {
	switch value := f.fields[name].(type) {
	case nil:
		return "", nil
	case string:
		return value, nil
	default:
		return "", errInvalidBody
	}
}

func (f *form) required(name string) (string, error) {
	value, err := f.text(name)
	if err == nil && value == "" {
		return "", invalid("%s: cannot be blank.", name)
	}

	return value, err
}

// content is what one kind of message adds to the conversation.
type content struct {
	body    string
	replyTo string
	upload  *multipart.FileHeader
	media   *store.Media
	// receipt starts the status text of the answer.
	receipt string
}

type messageKind struct {
	name string
	read func(*form) (content, error)
}

func (s *Server) send(kind messageKind) handlerFunc {
	return func(c *call, r *http.Request) (*response, error) {
		device, err := s.selectDevice(r)
		c.deviceID = device.ID
		if err != nil {
			return nil, err
		}
		f, err := readForm(c, r)
		if err != nil {
			return nil, err
		}
		if r.MultipartForm != nil {
			defer func() { _ = r.MultipartForm.RemoveAll() }()
		}
		key, err := idempotencyKey(r)
		if err != nil {
			return nil, err
		}

		phone, err := f.required("phone")
		if err != nil {
			return nil, err
		}
		chat, err := chatJID(phone)
		if err != nil {
			return nil, err
		}
		message, err := kind.read(f)
		if err != nil {
			return nil, err
		}
		if message.replyTo, err = f.text("reply_message_id"); err != nil {
			return nil, err
		}
		if value, ok := f.fields["scheduled_at"]; ok && value != "" && value != nil {
			return nil, &apiError{http.StatusNotImplemented, "NOT_SUPPORTED_BY_WAPIT", "Wapit does not support scheduled messages"}
		}

		if device, err = s.applyFault(c, r, device); err != nil {
			return nil, err
		}
		if !device.Paired() {
			return nil, errNotLoggedIn
		}

		// From here on the message arrives even when the client gives up, so that its retry can prove
		// that the idempotency key works.
		r = r.WithContext(context.WithoutCancel(r.Context()))

		return s.capture(r, device, kind.name, chat, phone, key, message, json.RawMessage(c.body))
	}
}

func (s *Server) capture(r *http.Request, device store.Device, kind, chat, phone, key string, message content, request json.RawMessage) (*response, error) {
	if message.upload != nil {
		file, err := message.upload.Open()
		if err != nil {
			return nil, err
		}
		defer file.Close()
		if message.media, err = s.store.SaveMedia(message.upload.Filename, contentType(message.upload), file); err != nil {
			return nil, fmt.Errorf("save upload: %w", err)
		}
	}
	if !json.Valid(request) {
		request = nil
	}
	headers, err := json.Marshal(visibleHeaders(r.Header))
	if err != nil {
		return nil, err
	}

	id, replayed, err := s.store.AddMessage(r.Context(), store.Message{
		ID: simulator.NewMessageID(), DeviceID: device.ID, Chat: chat, Direction: store.DirectionOut, Type: kind,
		Body: message.body, Media: message.media, ReplyTo: message.replyTo, Status: store.StatusSent, Request: request, Headers: headers,
	}, device.Phone, key)
	if err != nil || replayed {
		s.store.DiscardMedia(message.media)
	}
	if errors.Is(err, store.ErrKeyReused) {
		return nil, &apiError{http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "Idempotency-Key was already used for a send to a different recipient"}
	}
	if err != nil {
		return nil, err
	}
	if !replayed {
		s.simulator.Sent(id)
	}

	status := fmt.Sprintf("%s %s (server timestamp: %s)", message.receipt, phone, time.Now().Truncate(time.Second))

	return &response{status, map[string]string{"message_id": id, "status": status}}, nil
}

// selectDevice falls back to the only device, like GoWA, when the request names none.
func (s *Server) selectDevice(r *http.Request) (store.Device, error) {
	id := r.Header.Get("X-Device-Id")
	if decoded, err := url.QueryUnescape(id); err == nil {
		id = decoded
	}
	if id = strings.TrimSpace(id); id == "" {
		id = strings.TrimSpace(r.URL.Query().Get("device_id"))
	}
	if id == "" {
		devices, err := s.store.Devices(r.Context())
		if err != nil {
			return store.Device{}, err
		}
		if len(devices) != 1 {
			return store.Device{}, &apiError{http.StatusBadRequest, "DEVICE_ID_REQUIRED", "device_id is required via X-Device-Id header or device_id query"}
		}

		return devices[0], nil
	}

	device, err := s.store.Device(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		return store.Device{ID: id}, &apiError{http.StatusNotFound, "DEVICE_NOT_FOUND", "device not found; create a device first from /devices or provide a valid X-Device-Id"}
	}

	return device, err
}

// applyFault fails or delays the send when the UI asked for that. It returns the device as the
// fault left it.
func (s *Server) applyFault(c *call, r *http.Request, device store.Device) (store.Device, error) {
	fault, err := s.store.TakeFault(r.Context(), device.ID)
	if err != nil || fault == nil {
		return device, err
	}
	c.fault = fault.Kind

	switch fault.Kind {
	case store.FaultUnauthorized:
		return device, errUnauthorized
	case store.FaultServerError:
		return device, &apiError{http.StatusInternalServerError, "INTERNAL_SERVER_ERROR", "Simulated failure from Wapit"}
	case store.FaultLoggedOut:
		if err := s.simulator.LogOut(r.Context(), device); err != nil {
			return device, err
		}

		return device, errNotLoggedIn
	case store.FaultTimeout:
		select {
		case <-r.Context().Done():
		case <-time.After(timeoutFault):
		}

		return device, http.ErrAbortHandler
	default:
		time.Sleep(time.Duration(fault.DelaySeconds) * time.Second)
		device, err = s.store.Device(context.WithoutCancel(r.Context()), device.ID)

		return device, asNotFound(err)
	}
}

func idempotencyKey(r *http.Request) (string, error) {
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) == 0 {
		return "", nil
	}
	printable := !strings.ContainsFunc(keys[0], func(c rune) bool { return c < 0x20 || c > 0x7e })
	if len(keys[0]) > 255 || !printable || slices.ContainsFunc(keys, func(key string) bool { return key != keys[0] }) {
		return "", &apiError{http.StatusBadRequest, "INVALID_IDEMPOTENCY_KEY", "Provide a single Idempotency-Key of 1-255 printable ASCII characters"}
	}

	return keys[0], nil
}

func chatJID(phone string) (string, error) {
	number := strings.TrimPrefix(strings.TrimSpace(phone), "+")
	if number == "" {
		return "", invalid("phone number cannot be empty")
	}
	if number[0] == '0' {
		return "", invalid("phone number must be in international format (should not start with 0). For Indonesian numbers, use 62xxx format instead of 08xxx")
	}
	name, server, hasServer := strings.Cut(number, "@")
	switch {
	case hasServer && server != "s.whatsapp.net":
		return number, nil
	case !hasServer && len(number) > 15:
		return number + "@g.us", nil
	case name == "" || len(name) > 15 || strings.Trim(name, "0123456789") != "":
		return "", &apiError{http.StatusBadRequest, "INVALID_JID", "user is not registered"}
	default:
		return name + "@s.whatsapp.net", nil
	}
}

func visibleHeaders(header http.Header) map[string]string {
	visible := map[string]string{}
	for name, values := range header {
		visible[name] = strings.Join(values, ", ")
		if name == "Authorization" || name == "Cookie" {
			visible[name] = "•••"
		}
	}

	return visible
}

func contentType(file *multipart.FileHeader) string {
	declared, _, _ := mime.ParseMediaType(file.Header.Get("Content-Type"))
	if declared != "" && declared != "application/octet-stream" {
		return declared
	}
	content, err := file.Open()
	if err != nil {
		return "application/octet-stream"
	}
	defer content.Close()
	head := make([]byte, 512)
	n, _ := io.ReadFull(content, head)
	detected, _, _ := mime.ParseMediaType(http.DetectContentType(head[:n]))

	return detected
}

var textMessage = messageKind{"text", func(f *form) (content, error) {
	body, err := f.required("message")

	return content{body: body, receipt: "Message sent to"}, err
}}

var (
	imageMessage   = upload("image", "image", "Image", "Message sent to", maxImageSize, "image/jpeg", "image/jpg", "image/png")
	fileMessage    = upload("document", "file", "File", "Document sent to", maxFileSize)
	videoMessage   = upload("video", "video", "Video", "Video sent to", maxVideoSize, "video/mp4", "video/x-matroska", "video/avi", "video/x-msvideo")
	audioMessage   = upload("audio", "audio", "Audio", "Send audio success", maxFileSize)
	stickerMessage = upload("sticker", "sticker", "Sticker", "Sticker sent to", maxImageSize, "image/jpeg", "image/jpg", "image/png", "image/webp", "image/gif")
)

// upload reads a file field, or its "_url" twin. A URL is only recorded: Wapit never fetches it.
func upload(kind, field, label, receipt string, maxSize int64, allowed ...string) messageKind {
	return messageKind{kind, func(f *form) (content, error) {
		caption, err := f.text("caption")
		if err != nil {
			return content{}, err
		}
		link, err := f.text(field + "_url")
		if err != nil {
			return content{}, err
		}
		file := f.files[field]
		c := content{body: caption, upload: file, receipt: receipt}
		switch {
		case file == nil && link == "":
			return c, invalid("either %s or %sURL must be provided", label, label)
		case file != nil && link != "":
			return c, invalid("cannot provide both %s file and %sURL", label, label)
		case file == nil:
			if !validURL(link) {
				return c, invalid("%sURL must be a valid URL", label)
			}
			c.media = &store.Media{URL: link}
		case file.Size > maxSize:
			return c, invalid("%s exceeds the configured size limit of %d MB", label, maxSize/1_000_000)
		case len(allowed) > 0 && !slices.Contains(allowed, file.Header.Get("Content-Type")):
			return c, invalid("your %s is not allowed. please use %s", field, strings.Join(allowed, ", "))
		}

		return c, nil
	}}
}

func validURL(value string) bool {
	parsed, err := url.Parse(value)

	return err == nil && parsed.Host != "" && (parsed.Scheme == "http" || parsed.Scheme == "https")
}

var linkMessage = messageKind{"link", func(f *form) (content, error) {
	link, err := f.required("link")
	if err != nil {
		return content{}, err
	}
	if !validURL(link) {
		return content{}, invalid("link: must be a valid URL.")
	}
	caption, err := f.required("caption")

	return content{body: strings.TrimSpace(caption) + "\n" + link, receipt: "Link sent to"}, err
}}

var locationMessage = messageKind{"location", func(f *form) (content, error) {
	var place [2]string
	for i, axis := range []struct {
		name  string
		limit float64
	}{{"latitude", 90}, {"longitude", 180}} {
		value, err := f.required(axis.name)
		if err != nil {
			return content{}, err
		}
		degrees, err := strconv.ParseFloat(value, 64)
		if err != nil || !(degrees >= -axis.limit && degrees <= axis.limit) {
			return content{}, invalid("%s: must be a valid %s.", axis.name, axis.name)
		}
		place[i] = value
	}

	return content{body: place[0] + ", " + place[1], receipt: "Send location success"}, nil
}}

var contactMessage = messageKind{"contact", func(f *form) (content, error) {
	name, err := f.required("contact_name")
	if err != nil {
		return content{}, err
	}
	phone, err := f.required("contact_phone")
	if err != nil {
		return content{}, err
	}
	if _, err := chatJID(phone); err != nil {
		return content{}, invalid("contact %s", err)
	}

	return content{body: name + "\n+" + strings.TrimPrefix(phone, "+"), receipt: "Contact sent to"}, nil
}}
