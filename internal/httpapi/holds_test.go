package httpapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type apiResponse struct {
	status   int
	replayed bool
	body     map[string]any
}

func (r apiResponse) str(field string) string {
	v, _ := r.body[field].(string)
	return v
}

func (r apiResponse) errorCode() string {
	e, _ := r.body["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

func call(t *testing.T, srv *httptest.Server, method, path, user, key, body string) apiResponse {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if user != "" {
		req.Header.Set("X-User-ID", user)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Errorf("%s %s: %v", method, path, err)
		return apiResponse{}
	}
	defer resp.Body.Close()

	out := apiResponse{status: resp.StatusCode, replayed: resp.Header.Get("Idempotent-Replayed") == "true"}
	raw, _ := io.ReadAll(resp.Body)
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out.body); err != nil {
			t.Errorf("decode %s: %v", raw, err)
		}
	}
	return out
}

const holdA1 = `{"seat_id":"A1"}`

func TestHoldConfirmFlow(t *testing.T) {
	srv := newTestServer(t, "A1")

	hold := call(t, srv, "POST", "/events/e1/holds", "alice", "k-hold", holdA1)
	if hold.status != http.StatusCreated || hold.str("hold_id") == "" || hold.str("expires_at") == "" {
		t.Fatalf("hold = %+v, want 201 with hold_id and expires_at", hold)
	}
	holdID := hold.str("hold_id")

	if got := call(t, srv, "POST", "/holds/"+holdID+"/confirm", "bob", "k-bob", ""); got.status != http.StatusForbidden {
		t.Errorf("confirm by bob status = %d, want 403", got.status)
	}

	confirm := call(t, srv, "POST", "/holds/"+holdID+"/confirm", "alice", "k-confirm", "")
	if confirm.status != http.StatusCreated || confirm.str("booking_id") == "" {
		t.Fatalf("confirm = %+v, want 201 with booking_id", confirm)
	}

	if got := call(t, srv, "GET", "/bookings/"+confirm.str("booking_id"), "", "", ""); got.status != http.StatusOK {
		t.Errorf("GET booking status = %d, want 200", got.status)
	}
	if got := call(t, srv, "DELETE", "/holds/"+holdID, "alice", "", ""); got.status != http.StatusConflict || got.errorCode() != "hold_confirmed" {
		t.Errorf("release confirmed hold = %+v, want 409 hold_confirmed", got)
	}
}

func TestReleaseHold(t *testing.T) {
	srv := newTestServer(t, "A1")
	holdID := call(t, srv, "POST", "/events/e1/holds", "alice", "k1", holdA1).str("hold_id")

	if got := call(t, srv, "DELETE", "/holds/"+holdID, "alice", "", ""); got.status != http.StatusNoContent {
		t.Fatalf("release status = %d, want 204", got.status)
	}
	if got := call(t, srv, "POST", "/events/e1/holds", "bob", "k2", holdA1); got.status != http.StatusCreated {
		t.Errorf("bob hold after release status = %d, want 201", got.status)
	}
	if got := call(t, srv, "POST", "/holds/"+holdID+"/confirm", "alice", "k3", ""); got.status != http.StatusNotFound {
		t.Errorf("confirm replaced hold status = %d, want 404", got.status)
	}
}

func TestHoldRequiresHeaders(t *testing.T) {
	srv := newTestServer(t, "A1")
	tests := []struct {
		name, user, key string
	}{
		{"missing user", "", "k1"},
		{"missing idempotency key", "alice", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := call(t, srv, "POST", "/events/e1/holds", tt.user, tt.key, holdA1)
			if got.status != http.StatusBadRequest || got.errorCode() != "invalid_request" {
				t.Errorf("got %+v, want 400 invalid_request", got)
			}
		})
	}
}

func TestIdempotentRetryReplaysResponse(t *testing.T) {
	srv := newTestServer(t, "A1")

	first := call(t, srv, "POST", "/events/e1/holds", "alice", "k1", holdA1)
	retry := call(t, srv, "POST", "/events/e1/holds", "alice", "k1", holdA1)
	if first.status != http.StatusCreated || retry.status != http.StatusCreated {
		t.Fatalf("statuses = %d, %d; want 201, 201", first.status, retry.status)
	}
	if !retry.replayed || first.replayed {
		t.Errorf("replayed flags = %v, %v; want false, true", first.replayed, retry.replayed)
	}
	if first.str("hold_id") != retry.str("hold_id") {
		t.Errorf("retry hold_id = %s, want %s (same hold, not a new one)", retry.str("hold_id"), first.str("hold_id"))
	}

	holdID := first.str("hold_id")
	c1 := call(t, srv, "POST", "/holds/"+holdID+"/confirm", "alice", "k2", "")
	c2 := call(t, srv, "POST", "/holds/"+holdID+"/confirm", "alice", "k2", "")
	if c1.status != http.StatusCreated || c2.status != http.StatusCreated || c1.str("booking_id") != c2.str("booking_id") {
		t.Errorf("confirm retry = %+v / %+v, want the same 201 booking twice", c1, c2)
	}
}

func TestIdempotencyKeyReusedWithDifferentBody(t *testing.T) {
	srv := newTestServer(t, "A1", "A2")
	call(t, srv, "POST", "/events/e1/holds", "alice", "k1", holdA1)

	got := call(t, srv, "POST", "/events/e1/holds", "alice", "k1", `{"seat_id":"A2"}`)
	if got.status != http.StatusUnprocessableEntity || got.errorCode() != "idempotency_key_reused" {
		t.Errorf("got %+v, want 422 idempotency_key_reused", got)
	}
}

func TestIdempotencyStoresClientErrors(t *testing.T) {
	srv := newTestServer(t, "A1")
	call(t, srv, "POST", "/events/e1/holds", "alice", "k-alice", holdA1)

	first := call(t, srv, "POST", "/events/e1/holds", "bob", "k-bob", holdA1)
	retry := call(t, srv, "POST", "/events/e1/holds", "bob", "k-bob", holdA1)
	if first.status != http.StatusConflict || retry.status != http.StatusConflict || !retry.replayed {
		t.Errorf("got %d then %d (replayed=%v), want 409 then replayed 409", first.status, retry.status, retry.replayed)
	}
}

func TestConcurrentRetriesWithSameKey(t *testing.T) {
	const retries = 50
	srv := newTestServer(t, "A1")

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		results []apiResponse
		start   = make(chan struct{})
	)
	for range retries {
		wg.Go(func() {
			<-start
			r := call(t, srv, "POST", "/events/e1/holds", "alice", "same-key", holdA1)
			mu.Lock()
			results = append(results, r)
			mu.Unlock()
		})
	}
	close(start)
	wg.Wait()

	var executed int
	holdIDs := map[string]bool{}
	for _, r := range results {
		switch {
		case r.status == http.StatusCreated:
			holdIDs[r.str("hold_id")] = true
			if !r.replayed {
				executed++
			}
		case r.status == http.StatusConflict && r.errorCode() == "request_in_progress":
		default:
			t.Errorf("unexpected response %+v", r)
		}
	}
	if executed != 1 {
		t.Errorf("requests that actually ran = %d, want exactly 1", executed)
	}
	if len(holdIDs) != 1 {
		t.Errorf("distinct hold_ids = %d, want 1", len(holdIDs))
	}
}
