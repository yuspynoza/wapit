// Package gowa answers like the GoWA v10.7.0 API, without ever talking to WhatsApp.
package gowa

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"wapit/internal/simulator"
	"wapit/internal/store"
)

const (
	version        = "v10.7.0"
	maxRequestSize = 110_000_000
	maxLoggedBody  = 64 << 10
)

type Server struct {
	store     *store.Store
	simulator *simulator.Simulator
	// accounts holds "user:password" entries; with none, every request is let in.
	accounts []string
}

func New(st *store.Store, sim *simulator.Simulator, basicAuth string) *Server {
	var accounts []string
	for account := range strings.SplitSeq(basicAuth, ",") {
		if account = strings.TrimSpace(account); account != "" {
			accounts = append(accounts, account)
		}
	}

	return &Server{store: st, simulator: sim, accounts: accounts}
}

func (s *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "OK") })
	mux.HandleFunc("GET /statics/qrcode/{file}", s.qrImage)
	mux.HandleFunc("GET /statics/media/{file}", s.media)

	for pattern, handler := range map[string]handlerFunc{
		"GET /app/info":                s.appInfo,
		"GET /devices":                 s.listDevices,
		"POST /devices":                s.addDevice,
		"GET /devices/{id}":            s.showDevice,
		"DELETE /devices/{id}":         s.removeDevice,
		"GET /devices/{id}/login":      s.login,
		"POST /devices/{id}/logout":    s.logout,
		"POST /devices/{id}/reconnect": s.reconnect,
		"GET /devices/{id}/status":     s.status,
		"GET /devices/{id}/webhook":    s.showWebhook,
		"PATCH /devices/{id}/webhook":  s.updateWebhook,
		"POST /send/message":           s.send(textMessage),
		"POST /send/image":             s.send(imageMessage),
		"POST /send/file":              s.send(fileMessage),
		"POST /send/video":             s.send(videoMessage),
		"POST /send/audio":             s.send(audioMessage),
		"POST /send/sticker":           s.send(stickerMessage),
		"POST /send/link":              s.send(linkMessage),
		"POST /send/location":          s.send(locationMessage),
		"POST /send/contact":           s.send(contactMessage),
		"GET /user/my/groups":          s.myGroups,
		"POST /group":                  s.createGroup,
		"GET /group/info":              s.groupInfo,
		"GET /group/participants":      s.groupParticipants,
		"POST /group/participants":     s.manageParticipants("add", "join", "Success add participants"),
		"POST /group/participants/remove":  s.manageParticipants("remove", "leave", "Success delete participants"),
		"POST /group/participants/promote": s.manageParticipants("promote", "promote", "Success promote participants"),
		"POST /group/participants/demote":  s.manageParticipants("demote", "demote", "Success demote participants"),
		"POST /group/name":             s.setGroupName,
		"POST /group/topic":            s.setGroupTopic,
		"POST /group/leave":            s.leaveGroup,
		"GET /group/invite-link":       s.groupInviteLink,
		"POST /group/join-with-link":   s.joinGroupWithLink,
	} {
		mux.Handle(pattern, s.handle(handler))
	}

	// GoWA's other routes get an answer that says what is missing, and show up in the request log.
	unsupported := s.handle(func(_ *call, r *http.Request) (*response, error) {
		return nil, &apiError{http.StatusNotImplemented, "NOT_SUPPORTED_BY_WAPIT", fmt.Sprintf("Wapit does not support %s %s", r.Method, r.URL.Path)}
	})
	for _, root := range []string{
		"app", "devices", "user", "send", "message", "call", "chats", "chat", "labels", "group", "newsletter", "chatwoot", "metrics", "ws",
	} {
		mux.Handle("/"+root, unsupported)
		mux.Handle("/"+root+"/", unsupported)
	}
}

type response struct {
	Message string
	Results any
}

type apiError struct {
	Status  int
	Code    string
	Message string
}

func (e *apiError) Error() string { return e.Message }

func invalid(format string, args ...any) error {
	return &apiError{http.StatusBadRequest, "VALIDATION_ERROR", fmt.Sprintf(format, args...)}
}

var (
	errInvalidBody    = &apiError{http.StatusBadRequest, "INVALID_REQUEST", "Invalid request body"}
	errDeviceNotFound = &apiError{http.StatusNotFound, "NOT_FOUND", "device not found"}
	errNotLoggedIn    = &apiError{http.StatusConflict, "DEVICE_NOT_READY", "WhatsApp is not logged in"}
	errUnauthorized   = &apiError{http.StatusUnauthorized, "401", "Unauthorized"}
)

// call gathers what the request log needs while a request is handled.
type call struct {
	deviceID string
	body     string
	fault    store.FaultKind
}

type handlerFunc func(c *call, r *http.Request) (*response, error)

func (s *Server) handle(next handlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		c := &call{deviceID: r.PathValue("id")}
		r.Body = http.MaxBytesReader(w, r.Body, maxRequestSize)

		var res *response
		err := s.authorize(r)
		if err == nil {
			err = c.readBody(r)
		}
		if err == nil {
			res, err = next(c, r)
		}

		if errors.Is(err, http.ErrAbortHandler) {
			s.log(c, r, 0, "TIMEOUT", "", started)
			panic(http.ErrAbortHandler)
		}
		status, code, message, results := http.StatusOK, "SUCCESS", "", any(nil)
		if err == nil {
			message, results = res.Message, res.Results
		} else {
			failed, ok := errors.AsType[*apiError](err)
			if !ok {
				slog.Error("handle request", "method", r.Method, "path", r.URL.Path, "error", err)
				failed = &apiError{http.StatusInternalServerError, "INTERNAL_SERVER_ERROR", err.Error()}
			}
			status, code, message = failed.Status, failed.Code, failed.Message
		}
		s.log(c, r, status, code, message, started)

		if status == http.StatusUnauthorized {
			w.Header().Set("WWW-Authenticate", `Basic realm="Restricted"`)
			http.Error(w, "Unauthorized", status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Results any    `json:"results,omitempty"`
		}{code, message, results})
	})
}

func (s *Server) authorize(r *http.Request) error {
	if len(s.accounts) == 0 {
		return nil
	}
	username, password, _ := r.BasicAuth()
	if slices.ContainsFunc(s.accounts, func(account string) bool {
		return subtle.ConstantTimeCompare([]byte(account), []byte(username+":"+password)) == 1
	}) {
		return nil
	}

	return errUnauthorized
}

// readBody keeps a copy of plain bodies for the log. Uploads are described by their handler.
func (c *call) readBody(r *http.Request) error {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		return nil
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return errInvalidBody
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	c.body = string(body[:min(len(body), maxLoggedBody)])

	return nil
}

// log skips successful reads, which applications poll all the time.
func (s *Server) log(c *call, r *http.Request, status int, code, message string, started time.Time) {
	if r.Method == http.MethodGet && status == http.StatusOK {
		return
	}
	err := s.store.LogRequest(context.WithoutCancel(r.Context()), store.Request{
		Method: r.Method, Path: r.URL.Path, DeviceID: c.deviceID, Status: status, Code: code, Message: message,
		Fault: c.fault, Body: c.body, DurationMS: time.Since(started).Milliseconds(),
	})
	if err != nil {
		slog.Error("log request", "error", err)
	}
}

func (s *Server) appInfo(*call, *http.Request) (*response, error) {
	return &response{"Fetch app info success", map[string]any{
		"version": version, "os": "Wapit", "base_path": "", "statics_require_auth": false,
		"max_file_size": maxFileSize, "max_video_size": maxVideoSize, "max_image_size": maxImageSize,
		"chatwoot_enabled": false, "custom_link_preview": true, "blast_sends": false, "scheduled_sends": false,
		"device_proxy": false, "login_code_body": false, "webhook_headers": true, "voice_calls": false, "video_calls": false,
	}}, nil
}

func decode(r *http.Request, into any) error {
	err := json.NewDecoder(r.Body).Decode(into)
	if err != nil && !errors.Is(err, io.EOF) {
		return errInvalidBody
	}

	return nil
}
