package app_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"wapit/internal/app"
	"wapit/internal/simulator"
	"wapit/internal/store"
	"wapit/internal/webhook"
)

const png = "\x89PNG\r\n\x1a\n"

type wapit struct {
	t   *testing.T
	url string
}

type answer struct {
	Status  int
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Results map[string]any `json:"results"`
}

func start(t *testing.T, change func(*app.Options)) wapit {
	t.Helper()
	opts := app.Options{
		Store:   store.Options{Path: filepath.Join(t.TempDir(), "wapit.db")},
		Webhook: webhook.Options{Attempts: 3, RetryDelay: time.Millisecond, Timeout: 5 * time.Second},
		Pages:   fstest.MapFS{"index.html": {Data: []byte("<title>Wapit</title>")}},
	}
	if change != nil {
		change(&opts)
	}
	handler, err := app.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(func() {
		server.Close()
		if err := handler.Close(); err != nil {
			t.Error(err)
		}
	})

	return wapit{t: t, url: server.URL}
}

func (w wapit) do(method, path string, body any, headers ...string) (int, []byte) {
	w.t.Helper()
	var reader io.Reader
	switch body := body.(type) {
	case nil:
	case io.Reader:
		reader = body
	default:
		encoded, _ := json.Marshal(body)
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequest(method, w.url+path, reader)
	if err != nil {
		w.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer res.Body.Close()
	content, _ := io.ReadAll(res.Body)

	return res.StatusCode, content
}

func (w wapit) gowa(method, path string, body any, headers ...string) answer {
	w.t.Helper()
	status, content := w.do(method, path, body, headers...)
	a := answer{Status: status}
	_ = json.Unmarshal(content, &a)

	return a
}

func (w wapit) expect(got answer, status int, code string) answer {
	w.t.Helper()
	if got.Status != status || got.Code != code {
		w.t.Fatalf("got %d %s (%s), want %d %s", got.Status, got.Code, got.Message, status, code)
	}

	return got
}

// ui calls Wapit's own API and reads its answer into result.
func (w wapit) ui(method, path string, body, result any) {
	w.t.Helper()
	status, content := w.do(method, "/wapit/api"+path, body)
	if status != http.StatusOK {
		w.t.Fatalf("%s %s: %d %s", method, path, status, content)
	}
	if result != nil {
		if err := json.Unmarshal(content, result); err != nil {
			w.t.Fatal(err)
		}
	}
}

func (w wapit) pairedDevice(id string) {
	w.t.Helper()
	w.expect(w.gowa("POST", "/devices", map[string]string{"device_id": id}), 200, "SUCCESS")
	w.ui("POST", "/devices/"+id+"/pair", map[string]string{"phone": "+62 812-0000-0001"}, nil)
}

func (w wapit) text(phone, message string, headers ...string) answer {
	w.t.Helper()

	return w.gowa("POST", "/send/message", map[string]string{"phone": phone, "message": message}, headers...)
}

func (w wapit) messages(device, chat string) []store.Message {
	w.t.Helper()
	var messages []store.Message
	w.ui("GET", "/messages?"+url.Values{"device": {device}, "chat": {chat + "@s.whatsapp.net"}}.Encode(), nil, &messages)

	return messages
}

func multipartBody(t *testing.T, fields map[string]string, field, name, mime, content string) (io.Reader, string) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for name, value := range fields {
		_ = form.WriteField(name, value)
	}
	if field != "" {
		part, err := form.CreatePart(textproto.MIMEHeader{
			"Content-Disposition": {`form-data; name="` + field + `"; filename="` + name + `"`}, "Content-Type": {mime},
		})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(part, content)
	}
	_ = form.Close()

	return &body, form.FormDataContentType()
}

func TestDeviceIsPairedAndLoggedOut(t *testing.T) {
	w := start(t, nil)
	created := w.expect(w.gowa("POST", "/devices", map[string]string{"device_id": "org-1"}), 200, "SUCCESS")
	if created.Results["id"] != "org-1" || created.Results["state"] != "disconnected" {
		t.Fatalf("unexpected device: %v", created.Results)
	}
	w.expect(w.gowa("POST", "/devices", map[string]string{"device_id": "org-1"}), 409, "DEVICE_ALREADY_EXISTS")
	w.expect(w.gowa("GET", "/devices/nope/status", nil), 404, "NOT_FOUND")

	login := w.expect(w.gowa("GET", "/devices/org-1/login", nil), 200, "SUCCESS")
	link := login.Results["qr_link"].(string)
	if _, image := w.do("GET", strings.TrimPrefix(link, w.url), nil); http.DetectContentType(image) != "image/png" {
		t.Fatalf("%s is not a PNG", link)
	}
	if status := w.gowa("GET", "/devices/org-1/status", nil); status.Results["is_logged_in"] != false || status.Results["jid"] != "" {
		t.Fatalf("unexpected status: %v", status.Results)
	}

	w.ui("POST", "/devices/org-1/pair", map[string]string{"phone": "+62 812-0000-0001"}, nil)
	if status := w.gowa("GET", "/devices/org-1/status", nil); status.Results["is_logged_in"] != true || status.Results["jid"] != "6281200000001@s.whatsapp.net" {
		t.Fatalf("unexpected status: %v", status.Results)
	}
	w.expect(w.gowa("GET", "/devices/org-1/login", nil), 400, "ALREADY_LOGGED_IN")

	w.expect(w.gowa("POST", "/devices/org-1/logout", nil), 200, "SUCCESS")
	w.expect(w.text("6281234567890", "Halo"), 409, "DEVICE_NOT_READY")
	w.expect(w.gowa("DELETE", "/devices/org-1", nil), 200, "SUCCESS")
	w.expect(w.gowa("DELETE", "/devices/org-1", nil), 404, "NOT_FOUND")
}

func TestAutoPair(t *testing.T) {
	w := start(t, func(o *app.Options) { o.Simulator = simulator.Options{AutoPair: time.Millisecond} })
	w.gowa("POST", "/devices", map[string]string{"device_id": "org-1"})
	w.gowa("GET", "/devices/org-1/login", nil)
	eventually(t, func() bool { return w.gowa("GET", "/devices/org-1/status", nil).Results["is_logged_in"] == true })
}

func TestBasicAuthGuardsOnlyTheGowaAPI(t *testing.T) {
	w := start(t, func(o *app.Options) { o.BasicAuth = "admin:secret,isp:other" })
	if status, _ := w.do("GET", "/devices", nil); status != 401 {
		t.Fatalf("got %d without credentials", status)
	}
	for _, credentials := range []string{"admin:secret", "isp:other"} {
		req, _ := http.NewRequest("GET", w.url+"/devices", nil)
		username, password, _ := strings.Cut(credentials, ":")
		req.SetBasicAuth(username, password)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("%s: got %d", credentials, res.StatusCode)
		}
	}
	for _, path := range []string{"/", "/health", "/wapit/api/devices"} {
		if status, _ := w.do("GET", path, nil); status != 200 {
			t.Fatalf("%s: got %d", path, status)
		}
	}
}

func TestSendPicksTheDevice(t *testing.T) {
	w := start(t, nil)
	w.expect(w.text("6281234567890", "Halo"), 400, "DEVICE_ID_REQUIRED")
	w.pairedDevice("org-1")
	w.expect(w.text("6281234567890", "Halo"), 200, "SUCCESS")
	w.pairedDevice("org-2")
	w.expect(w.text("6281234567890", "Halo"), 400, "DEVICE_ID_REQUIRED")
	w.expect(w.text("6281234567890", "Halo", "X-Device-Id", "org-9"), 404, "DEVICE_NOT_FOUND")
	w.expect(w.text("6281234567890", "Halo", "X-Device-Id", "org-2"), 200, "SUCCESS")
	if n := len(w.messages("org-2", "6281234567890")); n != 1 {
		t.Fatalf("org-2 has %d messages", n)
	}
}

func TestSendRejectsWhatGowaRejects(t *testing.T) {
	w := start(t, nil)
	w.pairedDevice("org-1")
	for name, test := range map[string]struct {
		path string
		body any
		code string
	}{
		"no message":     {"/send/message", map[string]any{"phone": "62812345678"}, "VALIDATION_ERROR"},
		"local number":   {"/send/message", map[string]any{"phone": "0812345678", "message": "Halo"}, "VALIDATION_ERROR"},
		"numeric phone":  {"/send/message", map[string]any{"phone": 62812345678, "message": "Halo"}, "INVALID_REQUEST"},
		"broken json":    {"/send/message", strings.NewReader("{"), "INVALID_REQUEST"},
		"no image":       {"/send/image", map[string]any{"phone": "62812345678"}, "VALIDATION_ERROR"},
		"bad url":        {"/send/file", map[string]any{"phone": "62812345678", "file_url": "ftp://x/y"}, "VALIDATION_ERROR"},
		"far latitude":   {"/send/location", map[string]any{"phone": "62812345678", "latitude": "91", "longitude": "1"}, "VALIDATION_ERROR"},
		"no link header": {"/send/link", map[string]any{"phone": "62812345678", "link": "https://a.test"}, "VALIDATION_ERROR"},
	} {
		t.Run(name, func(t *testing.T) {
			wapit{t, w.url}.expect(w.gowa("POST", test.path, test.body), 400, test.code)
		})
	}
	w.expect(w.gowa("POST", "/send/poll", map[string]any{}), 501, "NOT_SUPPORTED_BY_WAPIT")
	w.expect(w.gowa("GET", "/user/info", nil), 501, "NOT_SUPPORTED_BY_WAPIT")

	var requests []store.Request
	w.ui("GET", "/requests", nil, &requests)
	if requests[0].Path != "/user/info" || requests[0].Status != 501 {
		t.Fatalf("unsupported call is not logged: %+v", requests[0])
	}
}

func TestIdempotencyKeyNeverSendsTwice(t *testing.T) {
	w := start(t, nil)
	w.pairedDevice("org-1")
	first := w.expect(w.text("6281234567890@s.whatsapp.net", "Halo", "Idempotency-Key", "a"), 200, "SUCCESS")
	again := w.expect(w.text("+6281234567890", "Halo", "Idempotency-Key", "a"), 200, "SUCCESS")
	if first.Results["message_id"] != again.Results["message_id"] {
		t.Fatal("the repeated send got another message id")
	}
	w.expect(w.text("6281234567899", "Halo", "Idempotency-Key", "a"), 409, "IDEMPOTENCY_KEY_REUSED")
	if n := len(w.messages("org-1", "6281234567890")); n != 1 {
		t.Fatalf("got %d messages", n)
	}

	w.ui("DELETE", "/messages", nil, nil)
	w.expect(w.text("6281234567899", "Halo", "Idempotency-Key", "a"), 200, "SUCCESS")
}

func TestMediaIsCapturedAndServedSafely(t *testing.T) {
	w := start(t, nil)
	w.pairedDevice("org-1")
	body, contentType := multipartBody(t, map[string]string{"phone": "6281234567890", "caption": "Bukti"}, "image", "bukti bayar.png", "image/png", png)
	w.expect(w.gowa("POST", "/send/image", body, "Content-Type", contentType), 200, "SUCCESS")
	body, contentType = multipartBody(t, map[string]string{"phone": "6281234567890"}, "file", "../x.html", "text/html", "<script>alert(1)</script>")
	w.expect(w.gowa("POST", "/send/file", body, "Content-Type", contentType), 200, "SUCCESS")
	body, contentType = multipartBody(t, map[string]string{"phone": "6281234567890"}, "image", "x.pdf", "application/pdf", "%PDF")
	w.expect(w.gowa("POST", "/send/image", body, "Content-Type", contentType), 400, "VALIDATION_ERROR")
	w.expect(w.gowa("POST", "/send/video", map[string]string{"phone": "6281234567890", "video_url": "https://a.test/v.mp4"}), 200, "SUCCESS")

	messages := w.messages("org-1", "6281234567890")
	if len(messages) != 3 {
		t.Fatalf("got %d messages", len(messages))
	}
	image, page, video := messages[0], messages[1], messages[2]
	if image.Type != "image" || image.Body != "Bukti" || image.Media.Name != "bukti bayar.png" || !strings.Contains(string(image.Request), "bukti bayar.png") {
		t.Fatalf("unexpected image: %+v", image)
	}
	if _, content := w.do("GET", "/statics/media/"+image.Media.File, nil); string(content) != png {
		t.Fatalf("got %q", content)
	}
	if video.Media.URL != "https://a.test/v.mp4" || video.Media.File != "" {
		t.Fatalf("unexpected video: %+v", video.Media)
	}
	res, err := http.Get(w.url + "/statics/media/" + page.Media.File)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.Header.Get("Content-Disposition") != "attachment" || !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("an uploaded page could run on Wapit's origin: %v", res.Header)
	}

	w.ui("DELETE", "/messages", nil, nil)
	if status, _ := w.do("GET", "/statics/media/"+image.Media.File, nil); status != 404 {
		t.Fatalf("the file survived its message: %d", status)
	}
}

func TestFaults(t *testing.T) {
	w := start(t, nil)
	w.pairedDevice("org-1")
	fault := func(kind string, more map[string]any) {
		input := map[string]any{"kind": kind, "remaining": 1}
		for name, value := range more {
			input[name] = value
		}
		w.ui("POST", "/faults", input, nil)
	}

	fault("server_error", map[string]any{"remaining": 2})
	w.expect(w.text("6281234567890", "Halo"), 500, "INTERNAL_SERVER_ERROR")
	w.expect(w.text("6281234567890", "Halo"), 500, "INTERNAL_SERVER_ERROR")
	w.expect(w.text("6281234567890", "Halo"), 200, "SUCCESS")

	fault("unauthorized", nil)
	if got := w.text("6281234567890", "Halo"); got.Status != 401 {
		t.Fatalf("got %d", got.Status)
	}

	fault("timeout", nil)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", w.url+"/send/message", strings.NewReader(`{"phone":"6281234567890","message":"Halo"}`))
	if res, err := http.DefaultClient.Do(req); err == nil {
		t.Fatalf("got an answer: %d", res.StatusCode)
	}

	// The client gives up on a slow send, but its retry must not send twice.
	fault("slow", map[string]any{"delay_seconds": 1})
	ctx, cancel = context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	req, _ = http.NewRequestWithContext(ctx, "POST", w.url+"/send/message", strings.NewReader(`{"phone":"6281234567890","message":"Pelan"}`))
	req.Header.Set("Idempotency-Key", "slow")
	if _, err := http.DefaultClient.Do(req); err == nil {
		t.Fatal("the slow send answered at once")
	}
	eventually(t, func() bool { return len(w.messages("org-1", "6281234567890")) == 2 })
	w.expect(w.text("6281234567890", "Pelan", "Idempotency-Key", "slow"), 200, "SUCCESS")
	if n := len(w.messages("org-1", "6281234567890")); n != 2 {
		t.Fatalf("got %d messages", n)
	}

	fault("logged_out", map[string]any{"device_id": "org-1"})
	w.expect(w.text("6281234567890", "Halo"), 409, "DEVICE_NOT_READY")
	if w.gowa("GET", "/devices/org-1/status", nil).Results["is_logged_in"] != false {
		t.Fatal("the device is still logged in")
	}

	var faults []store.Fault
	w.ui("GET", "/faults", nil, &faults)
	if len(faults) != 0 {
		t.Fatalf("faults are left: %+v", faults)
	}
	var requests []store.Request
	w.ui("GET", "/requests", nil, &requests)
	kinds := map[store.FaultKind]int{}
	for _, r := range requests {
		kinds[r.Fault]++
	}
	if kinds["server_error"] != 2 || kinds["unauthorized"] != 1 || kinds["timeout"] != 1 || kinds["slow"] != 1 || kinds["logged_out"] != 1 {
		t.Fatalf("faults are not logged: %v", kinds)
	}
}

type received struct {
	header http.Header
	body   string
}

func receiver(t *testing.T, statuses ...int) (string, <-chan received) {
	t.Helper()
	calls := make(chan received, 20)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		status := 200
		if len(statuses) > 0 {
			status, statuses = statuses[0], statuses[1:]
		}
		w.WriteHeader(status)
		calls <- received{r.Header, string(body)}
	}))
	t.Cleanup(server.Close)

	return server.URL, calls
}

func next(t *testing.T, calls <-chan received) (received, map[string]any) {
	t.Helper()
	select {
	case call := <-calls:
		var event map[string]any
		if err := json.Unmarshal([]byte(call.body), &event); err != nil {
			t.Fatal(err)
		}

		return call, event
	case <-time.After(5 * time.Second):
		t.Fatal("no webhook arrived")
	}

	return received{}, nil
}

func signature(secret, value string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(value))

	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestCustomerRepliesThroughWebhook(t *testing.T) {
	address, calls := receiver(t)
	w := start(t, func(o *app.Options) {
		o.Webhook.Global = store.Webhook{URL: address, Secret: "rahasia", Events: "message, MESSAGE.ACK"}
	})
	w.pairedDevice("org-1")
	sent := w.text("6281234567890", "Tagihan").Results["message_id"].(string)

	w.ui("POST", "/messages/"+sent+"/receipt", map[string]string{"status": "read"}, nil)
	call, event := next(t, calls)
	payload := event["payload"].(map[string]any)
	if event["event"] != "message.ack" || event["device_id"] != "org-1" || event["device_jid"] != "6281200000001@s.whatsapp.net" ||
		payload["receipt_type"] != "read" || payload["ids"].([]any)[0] != sent {
		t.Fatalf("unexpected event: %s", call.body)
	}
	if call.header.Get("X-Hub-Signature-256") != signature("rahasia", call.body) ||
		call.header.Get("X-Webhook-Signature-256") != signature("rahasia", call.header.Get("X-Webhook-Timestamp")+"."+call.body) {
		t.Fatal("wrong signature")
	}
	// A receipt never goes backwards.
	w.ui("POST", "/messages/"+sent+"/receipt", map[string]string{"status": "delivered"}, nil)

	body, contentType := multipartBody(t, map[string]string{
		"device": "org-1", "chat": "+62 812-3456-7890", "name": "Budi", "body": "Sudah bayar", "reply_to": sent,
	}, "file", "bukti.png", "image/png", png)
	if status, content := w.do("POST", "/wapit/api/messages", body, "Content-Type", contentType); status != 200 {
		t.Fatalf("got %d %s", status, content)
	}
	call, event = next(t, calls)
	payload = event["payload"].(map[string]any)
	if event["event"] != "message" || payload["from"] != "6281234567890@s.whatsapp.net" || payload["from_name"] != "Budi" ||
		payload["body"] != "Sudah bayar" || payload["replied_to_id"] != sent || payload["quoted_body"] != "Tagihan" {
		t.Fatalf("unexpected event: %s", call.body)
	}
	path := payload["image"].(map[string]any)["path"].(string)
	if _, content := w.do("GET", "/"+path, nil); string(content) != png {
		t.Fatalf("got %q from %s", content, path)
	}
	if messages := w.messages("org-1", "6281234567890"); len(messages) != 2 || messages[1].ReplyTo != sent {
		t.Fatalf("unexpected messages: %+v", messages)
	}
}

func TestWebhookRetriesAndResends(t *testing.T) {
	address, calls := receiver(t, 500, 503, 500)
	w := start(t, nil)
	w.expect(w.gowa("POST", "/devices", map[string]any{"device_id": "org-1", "webhook_url": address, "webhook_secret": "device", "webhook_events": "device.connected",
		"webhook_headers": map[string]string{"Authorization": "Bearer x"}}), 200, "SUCCESS")
	w.ui("POST", "/devices/org-1/pair", map[string]string{}, nil)

	var id string
	for _, attempt := range []string{"1", "2", "3"} {
		call, _ := next(t, calls)
		if call.header.Get("X-Webhook-Attempt") != attempt || call.header.Get("Authorization") != "Bearer x" ||
			call.header.Get("X-Hub-Signature-256") != signature("device", call.body) {
			t.Fatalf("unexpected headers: %v", call.header)
		}
		if id == "" {
			id = call.header.Get("X-Webhook-Request-Id")
		}
		if call.header.Get("X-Webhook-Request-Id") != id {
			t.Fatal("a retry got another request id")
		}
	}
	delivery := func() store.Delivery {
		var deliveries []store.Delivery
		w.ui("GET", "/deliveries", nil, &deliveries)
		if len(deliveries) != 1 {
			t.Fatalf("got %d deliveries", len(deliveries))
		}

		return deliveries[0]
	}
	eventually(t, func() bool {
		d := delivery()
		return d.Status == "failed" && d.Attempts == 3 && d.ResponseStatus == 500
	})

	w.ui("POST", "/deliveries/"+id+"/resend", nil, nil)
	if call, _ := next(t, calls); call.header.Get("X-Webhook-Request-Id") != id {
		t.Fatal("the resend got another request id")
	}
	eventually(t, func() bool { return delivery().Status == "success" })
}

func TestDeviceWebhookSettings(t *testing.T) {
	w := start(t, nil)
	w.pairedDevice("org-1")
	set := w.expect(w.gowa("PATCH", "/devices/org-1/webhook", map[string]any{"webhook_url": "http://a.test", "webhook_secret": "s"}), 200, "SUCCESS")
	if set.Results["webhook_secret_set"] != true {
		t.Fatalf("unexpected settings: %v", set.Results)
	}
	kept := w.gowa("PATCH", "/devices/org-1/webhook", map[string]any{"webhook_events": "message"})
	if kept.Results["webhook_url"] != "http://a.test" || kept.Results["webhook_secret_set"] != true {
		t.Fatalf("a partial update lost settings: %v", kept.Results)
	}
	moved := w.gowa("PATCH", "/devices/org-1/webhook", map[string]any{"webhook_url": "http://b.test"})
	if moved.Results["webhook_secret_set"] != false {
		t.Fatal("the secret moved along to another receiver")
	}
	w.expect(w.gowa("PATCH", "/devices/org-1/webhook", map[string]any{"webhook_headers": map[string]string{"x-webhook-attempt": "1"}}), 400, "VALIDATION_ERROR")
}

func TestChatsSearchAndRetention(t *testing.T) {
	w := start(t, func(o *app.Options) { o.Store.MaxMessages = 3 })
	w.pairedDevice("org-1")
	w.text("6281111111111", "Pesan lama")
	w.text("6281234567890", "Tagihan 100% lunas")
	w.text("6281234567890", "Terima kasih")
	w.text("6281399999999", "Halo_dunia")

	search := func(text string) []store.Chat {
		var chats []store.Chat
		w.ui("GET", "/chats?"+url.Values{"search": {text}}.Encode(), nil, &chats)

		return chats
	}
	if chats := search(""); len(chats) != 2 || chats[0].Last.Body != "Halo_dunia" || chats[1].Count != 2 || chats[1].Unseen != 2 {
		t.Fatalf("unexpected chats: %+v", chats)
	}
	if chats := search("100%"); len(chats) != 1 || chats[0].Last.Body != "Tagihan 100% lunas" {
		t.Fatalf("unexpected chats: %+v", chats)
	}
	for _, number := range []string{"+62 812-3456", "0812-3456"} {
		if chats := search(number); len(chats) != 1 {
			t.Fatalf("%s: unexpected chats: %+v", number, chats)
		}
	}
	if chats := search("o_d"); len(chats) != 1 {
		t.Fatalf("unexpected chats: %+v", chats)
	}
	if chats := search("tidak ada"); len(chats) != 0 {
		t.Fatalf("unexpected chats: %+v", chats)
	}

	w.ui("POST", "/chats/seen", map[string]string{"device": "org-1", "chat": "6281234567890@s.whatsapp.net"}, nil)
	if chats := search(""); chats[1].Unseen != 0 {
		t.Fatalf("still unseen: %+v", chats[1])
	}
}

func TestMessagesSurviveARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "wapit.db")
	opts := func(o *app.Options) { o.Store.Path = path }
	t.Run("before", func(t *testing.T) {
		w := start(t, opts)
		w.pairedDevice("org-1")
		w.text("6281234567890", "Halo", "Idempotency-Key", "a")
	})
	w := start(t, opts)
	w.expect(w.text("6281234567890", "Halo", "Idempotency-Key", "a"), 200, "SUCCESS")
	if messages := w.messages("org-1", "6281234567890"); len(messages) != 1 || messages[0].Body != "Halo" {
		t.Fatalf("unexpected messages: %+v", messages)
	}
}

func TestEventsAnnounceChanges(t *testing.T) {
	w := start(t, nil)
	w.pairedDevice("org-1")
	req, _ := http.NewRequestWithContext(t.Context(), "GET", w.url+"/wapit/api/events", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	lines := bufio.NewScanner(res.Body)
	lines.Scan()
	w.text("6281234567890", "Halo")
	for lines.Scan() {
		if lines.Text() == "data: messages" {
			return
		}
	}
	t.Fatal("the message was not announced")
}

func TestOtherWebsitesCannotChangeAnything(t *testing.T) {
	w := start(t, nil)
	for _, path := range []string{"/wapit/api/faults", "/devices"} {
		if status, _ := w.do("POST", path, map[string]string{}, "Sec-Fetch-Site", "cross-site"); status != 403 {
			t.Fatalf("%s: got %d", path, status)
		}
	}
}

func eventually(t *testing.T, check func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if check() {
			return
		}
	}
	t.Fatal("it never happened")
}
