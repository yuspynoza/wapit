// Package inbox is the API behind Wapit's own pages.
package inbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"wapit/internal/simulator"
	"wapit/internal/store"
	"wapit/internal/webhook"
)

const maxAttachment = 50_000_000

type Server struct {
	store     *store.Store
	simulator *simulator.Simulator
	webhooks  *webhook.Sender
}

func New(st *store.Store, sim *simulator.Simulator, webhooks *webhook.Sender) *Server {
	return &Server{store: st, simulator: sim, webhooks: webhooks}
}

func (s *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /wapit/api/events", s.events)

	for pattern, handler := range map[string]func(*http.Request) (any, error){
		"GET /wapit/api/devices":                                         s.devices,
		"POST /wapit/api/devices/{id}/pair":                              s.pair,
		"POST /wapit/api/devices/{id}/logout":                            s.logout,
		"DELETE /wapit/api/devices/{id}":                                 s.deleteDevice,
		"GET /wapit/api/groups":                                          s.groups,
		"POST /wapit/api/groups":                                         s.createGroup,
		"PATCH /wapit/api/groups/{device}/{jid}":                         s.updateGroup,
		"DELETE /wapit/api/groups/{device}/{jid}":                        s.deleteGroup,
		"POST /wapit/api/groups/{device}/{jid}/invite-link":              s.resetGroupInviteLink,
		"POST /wapit/api/groups/{device}/{jid}/participants":             s.addGroupParticipant,
		"PATCH /wapit/api/groups/{device}/{jid}/participants/{member}":   s.updateGroupParticipant,
		"DELETE /wapit/api/groups/{device}/{jid}/participants/{member}":  s.removeGroupParticipant,
		"GET /wapit/api/chats":                                           s.chats,
		"POST /wapit/api/chats/seen":                                     s.seen,
		"GET /wapit/api/messages":                                        s.messages,
		"POST /wapit/api/messages":                                       s.receive,
		"DELETE /wapit/api/messages":                                     s.clear,
		"POST /wapit/api/messages/{id}/receipt":                          s.receipt,
		"GET /wapit/api/faults":                                          s.faults,
		"POST /wapit/api/faults":                                         s.addFault,
		"DELETE /wapit/api/faults/{id}":                                  s.deleteFault,
		"GET /wapit/api/requests":                                        s.requests,
		"DELETE /wapit/api/requests":                                     s.clearRequests,
		"GET /wapit/api/deliveries":                                      s.deliveries,
		"DELETE /wapit/api/deliveries":                                   s.clearDeliveries,
		"POST /wapit/api/deliveries/{id}/resend":                         s.resend,
	} {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) { respond(w, r, handler) })
	}
}

func respond(w http.ResponseWriter, r *http.Request, handler func(*http.Request) (any, error)) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAttachment)
	result, err := handler(r)
	status := http.StatusOK
	if err != nil {
		var problem problem
		switch {
		case errors.As(err, &problem):
			status = http.StatusUnprocessableEntity
		case errors.Is(err, simulator.ErrNotPaired), errors.Is(err, simulator.ErrInvalidPhone):
			status = http.StatusUnprocessableEntity
		case errors.Is(err, webhook.ErrPending):
			status, err = http.StatusConflict, errors.New("Webhook ini masih dikirim.")
		case errors.Is(err, store.ErrNotFound):
			status, err = http.StatusNotFound, errors.New("Data tidak ditemukan.")
		default:
			slog.Error("handle request", "method", r.Method, "path", r.URL.Path, "error", err)
			status = http.StatusInternalServerError
		}
		result = map[string]string{"message": err.Error()}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(result)
}

// problem is a mistake in the input that the page shows as is.
type problem string

func (p problem) Error() string { return string(p) }

func decode(r *http.Request, into any) error {
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		return problem("Isian tidak valid.")
	}

	return nil
}

// events tells open pages what changed. They load the data themselves.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	changes := s.store.Subscribe()
	defer changes.Close()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	out := http.NewResponseController(w)
	keepAlive := time.NewTicker(25 * time.Second)
	defer keepAlive.Stop()

	fmt.Fprint(w, ": connected\n\n")
	for {
		if out.Flush() != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-keepAlive.C:
			fmt.Fprint(w, ": keep-alive\n\n")
		case <-changes.Changed():
			for _, topic := range changes.Take() {
				fmt.Fprintf(w, "data: %s\n\n", topic)
			}
		}
	}
}

func (s *Server) devices(r *http.Request) (any, error) {
	devices, err := s.store.Devices(r.Context())
	if err != nil {
		return nil, err
	}
	type device struct {
		store.Device
		// WebhookURL is where this device's events go; it is empty when nobody receives them.
		WebhookURL     string `json:"webhook_url"`
		SuggestedPhone string `json:"suggested_phone"`
	}
	list := make([]device, len(devices))
	for i, d := range devices {
		list[i] = device{Device: d, WebhookURL: d.Webhook.URL, SuggestedPhone: simulator.DefaultPhone(d.ID)}
		if list[i].WebhookURL == "" {
			list[i].WebhookURL = s.webhooks.GlobalURL()
		}
	}

	return list, nil
}

func (s *Server) pair(r *http.Request) (any, error) {
	var input struct {
		Phone string `json:"phone"`
	}
	if err := decode(r, &input); err != nil {
		return nil, err
	}

	return nil, s.simulator.Pair(r.Context(), r.PathValue("id"), input.Phone)
}

func (s *Server) logout(r *http.Request) (any, error) {
	device, err := s.store.Device(r.Context(), r.PathValue("id"))
	if err != nil {
		return nil, err
	}

	return nil, s.simulator.LogOut(r.Context(), device)
}

func (s *Server) deleteDevice(r *http.Request) (any, error) {
	return nil, s.store.DeleteDevice(r.Context(), r.PathValue("id"))
}

func (s *Server) chats(r *http.Request) (any, error) {
	query := r.URL.Query()

	return s.store.Chats(r.Context(), query.Get("device"), strings.TrimSpace(query.Get("search")))
}

func (s *Server) seen(r *http.Request) (any, error) {
	var input struct {
		Device string `json:"device"`
		Chat   string `json:"chat"`
	}
	if err := decode(r, &input); err != nil {
		return nil, err
	}

	return nil, s.store.MarkSeen(r.Context(), input.Device, input.Chat)
}

func (s *Server) messages(r *http.Request) (any, error) {
	query := r.URL.Query()

	return s.store.Messages(r.Context(), query.Get("device"), query.Get("chat"))
}

func (s *Server) clear(r *http.Request) (any, error) {
	query := r.URL.Query()

	return nil, s.store.Clear(r.Context(), query.Get("device"), query.Get("chat"))
}

func (s *Server) receipt(r *http.Request) (any, error) {
	var input struct {
		Status string `json:"status"`
	}
	if err := decode(r, &input); err != nil {
		return nil, err
	}
	if input.Status != store.StatusDelivered && input.Status != store.StatusRead {
		return nil, problem("Status harus delivered atau read.")
	}

	return nil, s.simulator.Acknowledge(r.Context(), r.PathValue("id"), input.Status)
}

// receive lets the page write a message as the customer.
func (s *Server) receive(r *http.Request) (any, error) {
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		return nil, problem("Pesan tidak bisa dibaca, atau lampirannya lebih dari 50 MB.")
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()

	device, err := s.store.Device(r.Context(), r.FormValue("device"))
	if err != nil {
		return nil, err
	}
	if !device.Paired() {
		return nil, simulator.ErrNotPaired
	}
	chat := strings.TrimSpace(r.FormValue("chat"))
	if !strings.Contains(chat, "@") {
		if chat, err = simulator.CleanPhone(chat); err != nil {
			return nil, err
		}
		chat += "@s.whatsapp.net"
	}

	name := strings.TrimSpace(r.FormValue("name"))
	sender := ""
	if strings.HasSuffix(chat, "@g.us") {
		rawSender := strings.TrimSpace(r.FormValue("sender"))
		if rawSender == "" {
			return nil, problem("Pilih atau isi nomor pengirim di grup.")
		}
		rawSender, _, _ = strings.Cut(rawSender, "@")
		phone, err := simulator.CleanPhone(rawSender)
		if err != nil {
			return nil, err
		}
		sender = phone + "@s.whatsapp.net"
		if name == "" {
			if member, err := s.store.GroupParticipant(r.Context(), device.ID, chat, sender); err == nil && member.DisplayName != "" {
				name = member.DisplayName
			}
		}
	}

	in := simulator.Incoming{
		Device: device, Chat: chat, Sender: sender, Name: name,
		Body: strings.TrimSpace(r.FormValue("body")), Type: "text", ReplyTo: r.FormValue("reply_to"),
	}

	file, header, err := r.FormFile("file")
	if err == nil {
		defer file.Close()
		mediaType, _, _ := mime.ParseMediaType(header.Header.Get("Content-Type"))
		in.Type = "document"
		if kind, _, _ := strings.Cut(mediaType, "/"); kind == "image" || kind == "video" || kind == "audio" {
			in.Type = kind
		}
		if in.Media, err = s.store.SaveMedia(header.Filename, mediaType, file); err != nil {
			return nil, err
		}
	} else if in.Body == "" {
		return nil, problem("Tulis pesan atau pilih lampiran.")
	}

	if err := s.simulator.Receive(r.Context(), in); err != nil {
		return nil, err
	}

	return nil, nil
}

func (s *Server) faults(r *http.Request) (any, error) {
	return s.store.Faults(r.Context())
}

func (s *Server) addFault(r *http.Request) (any, error) {
	var input struct {
		DeviceID     string          `json:"device_id"`
		Kind         store.FaultKind `json:"kind"`
		DelaySeconds int             `json:"delay_seconds"`
		Remaining    *int            `json:"remaining"`
	}
	if err := decode(r, &input); err != nil {
		return nil, err
	}
	switch {
	case !input.Kind.Valid():
		return nil, problem("Pilih jenis error.")
	case input.Remaining != nil && *input.Remaining < 1:
		return nil, problem("Jumlah pengiriman minimal 1.")
	case input.Kind == store.FaultSlow && (input.DelaySeconds < 1 || input.DelaySeconds > 120):
		return nil, problem("Jeda harus 1–120 detik.")
	}
	if input.Kind != store.FaultSlow {
		input.DelaySeconds = 0
	}
	if input.DeviceID != "" {
		if _, err := s.store.Device(r.Context(), input.DeviceID); err != nil {
			return nil, err
		}
	}

	return nil, s.store.AddFault(r.Context(), store.Fault{
		DeviceID: input.DeviceID, Kind: input.Kind, DelaySeconds: input.DelaySeconds, Remaining: input.Remaining,
	})
}

func (s *Server) deleteFault(r *http.Request) (any, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return nil, store.ErrNotFound
	}

	return nil, s.store.DeleteFault(r.Context(), id)
}

func (s *Server) requests(r *http.Request) (any, error) { return s.store.Requests(r.Context()) }

func (s *Server) clearRequests(r *http.Request) (any, error) {
	return nil, s.store.ClearRequests(r.Context())
}

func (s *Server) deliveries(r *http.Request) (any, error) { return s.store.Deliveries(r.Context()) }

func (s *Server) clearDeliveries(r *http.Request) (any, error) {
	return nil, s.store.ClearDeliveries(r.Context())
}

func (s *Server) resend(r *http.Request) (any, error) {
	return nil, s.webhooks.Resend(r.Context(), r.PathValue("id"))
}
