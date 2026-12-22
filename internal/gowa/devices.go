package gowa

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
	"uuid"

	"github.com/skip2/go-qrcode"

	"wapit/internal/store"
	"wapit/internal/webhook"
)

const qrDuration = 30

func deviceInfo(d store.Device) map[string]any {
	info := map[string]any{
		"id": d.ID, "phone_number": d.Phone, "display_name": "", "state": "disconnected", "jid": d.JID(),
		"created_at": d.CreatedAt.Format(time.RFC3339),
	}
	if d.Paired() {
		info["display_name"], info["state"] = "Wapit "+d.Phone, "logged_in"
	}

	return info
}

func webhookInfo(hook store.Webhook) map[string]any {
	return map[string]any{
		"webhook_url": hook.URL, "webhook_secret_set": hook.Secret != "", "webhook_headers_set": len(hook.Headers) > 0,
		"webhook_events": hook.Events, "webhook_insecure_skip_verify": hook.InsecureSkipVerify,
	}
}

func (s *Server) pathDevice(r *http.Request) (store.Device, error) {
	device, err := s.store.Device(r.Context(), r.PathValue("id"))

	return device, asNotFound(err)
}

func asNotFound(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return errDeviceNotFound
	}

	return err
}

func (s *Server) listDevices(_ *call, r *http.Request) (*response, error) {
	limit, offset := 0, 0
	for name, value := range map[string]*int{"limit": &limit, "offset": &offset} {
		if raw := r.URL.Query().Get(name); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 0 || (name == "limit" && n > 100) {
				return nil, invalid("%s: invalid value", name)
			}
			*value = n
		}
	}
	devices, err := s.store.Devices(r.Context())
	if err != nil {
		return nil, err
	}

	page := devices[min(offset, len(devices)):]
	if limit > 0 {
		page = page[:min(limit, len(page))]
	}
	data := make([]map[string]any, len(page))
	for i, device := range page {
		data[i] = deviceInfo(device)
	}

	return &response{"List devices", map[string]any{
		"data": data, "pagination": map[string]int{"limit": limit, "offset": offset, "total": len(devices)},
	}}, nil
}

// webhookPatch leaves out what the request did not mention.
type webhookPatch struct {
	URL                *string            `json:"webhook_url"`
	Secret             *string            `json:"webhook_secret"`
	Events             *string            `json:"webhook_events"`
	InsecureSkipVerify *bool              `json:"webhook_insecure_skip_verify"`
	Headers            *map[string]string `json:"webhook_headers"`
}

func (p webhookPatch) apply(hook store.Webhook) (store.Webhook, error) {
	if p.URL != nil {
		if err := webhook.ValidateURLs(*p.URL); err != nil {
			return hook, invalid("%s", err)
		}
		// Credentials belong to a receiver, so they do not move along to another one.
		if *p.URL != hook.URL {
			hook.Secret, hook.Headers = "", nil
		}
		hook.URL = *p.URL
	}
	if p.Headers != nil {
		if err := webhook.ValidateHeaders(*p.Headers); err != nil {
			return hook, invalid("%s", err)
		}
		hook.Headers = *p.Headers
	}
	if p.Secret != nil {
		hook.Secret = *p.Secret
	}
	if p.Events != nil {
		hook.Events = *p.Events
	}
	if p.InsecureSkipVerify != nil {
		hook.InsecureSkipVerify = *p.InsecureSkipVerify
	}

	return hook, nil
}

func (s *Server) addDevice(c *call, r *http.Request) (*response, error) {
	var input struct {
		DeviceID string `json:"device_id"`
		webhookPatch
	}
	if err := decode(r, &input); err != nil {
		return nil, err
	}
	if input.DeviceID == "" {
		input.DeviceID = uuid.New().String()
	}
	c.deviceID = input.DeviceID
	hook, err := input.apply(store.Webhook{})
	if err != nil {
		return nil, err
	}

	device, err := s.store.CreateDevice(r.Context(), store.Device{ID: input.DeviceID, Webhook: hook})
	if errors.Is(err, store.ErrDeviceExists) {
		return nil, &apiError{http.StatusConflict, "DEVICE_ALREADY_EXISTS", fmt.Sprintf("device %s already exists", input.DeviceID)}
	}
	if err != nil {
		return nil, err
	}

	result := deviceInfo(device)
	delete(result, "phone_number")
	if hook.URL != "" {
		for name, value := range webhookInfo(hook) {
			result[name] = value
		}
	}

	return &response{"Device added", result}, nil
}

func (s *Server) showDevice(_ *call, r *http.Request) (*response, error) {
	device, err := s.pathDevice(r)
	if err != nil {
		return nil, err
	}

	return &response{"Device info", deviceInfo(device)}, nil
}

func (s *Server) removeDevice(_ *call, r *http.Request) (*response, error) {
	if err := s.store.DeleteDevice(r.Context(), r.PathValue("id")); err != nil {
		return nil, asNotFound(err)
	}

	return &response{"Device removed", nil}, nil
}

func (s *Server) login(_ *call, r *http.Request) (*response, error) {
	device, err := s.pathDevice(r)
	if err != nil {
		return nil, err
	}
	if device.Paired() {
		return nil, &apiError{http.StatusBadRequest, "ALREADY_LOGGED_IN", "you are already logged in."}
	}
	s.simulator.QRRequested(device.ID)

	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}

	return &response{"Login success", map[string]any{
		"device_id":   device.ID,
		"qr_link":     fmt.Sprintf("%s://%s/statics/qrcode/scan-qr-%s.png", scheme, r.Host, uuid.New()),
		"qr_duration": qrDuration,
	}}, nil
}

// qrImage draws a real QR code whose text explains itself to whoever scans it with a phone.
func (s *Server) qrImage(w http.ResponseWriter, r *http.Request) {
	image, err := qrcode.Encode("QR tiruan dari Wapit. Buka http://"+r.Host+" lalu klik Simulasikan scan. "+r.PathValue("file"), qrcode.Medium, 512)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(image)
}

func (s *Server) logout(_ *call, r *http.Request) (*response, error) {
	id := r.PathValue("id")
	if err := s.store.SetPhone(r.Context(), id, ""); err != nil {
		return nil, asNotFound(err)
	}

	return &response{"Logout requested", map[string]string{"device_id": id}}, nil
}

func (s *Server) reconnect(_ *call, r *http.Request) (*response, error) {
	device, err := s.pathDevice(r)
	if err != nil {
		return nil, err
	}
	if !device.Paired() {
		return nil, errNotLoggedIn
	}

	return &response{"Reconnect requested", map[string]string{"device_id": device.ID}}, nil
}

func (s *Server) status(_ *call, r *http.Request) (*response, error) {
	device, err := s.pathDevice(r)
	if err != nil {
		return nil, err
	}

	return &response{"Device status", map[string]any{
		"device_id": device.ID, "is_connected": device.Paired(), "is_logged_in": device.Paired(), "jid": device.JID(), "is_business": false,
	}}, nil
}

func (s *Server) showWebhook(_ *call, r *http.Request) (*response, error) {
	device, err := s.pathDevice(r)
	if err != nil {
		return nil, err
	}
	result := webhookInfo(device.Webhook)
	result["device_id"] = device.ID

	return &response{"Device webhook retrieved", result}, nil
}

func (s *Server) updateWebhook(_ *call, r *http.Request) (*response, error) {
	device, err := s.pathDevice(r)
	if err != nil {
		return nil, err
	}
	var patch webhookPatch
	if err := decode(r, &patch); err != nil {
		return nil, err
	}
	hook, err := patch.apply(device.Webhook)
	if err != nil {
		return nil, err
	}
	if err := s.store.SetWebhook(r.Context(), device.ID, hook); err != nil {
		return nil, asNotFound(err)
	}
	result := webhookInfo(hook)
	result["device_id"] = device.ID

	return &response{"Device webhook updated", result}, nil
}
