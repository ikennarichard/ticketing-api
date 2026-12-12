package httpapi_test

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"ticketing-api/internal/booking"
	"ticketing-api/internal/httpapi"
	"ticketing-api/internal/store/memory"
)

func newTestServer(t *testing.T, seatIDs ...string) *httptest.Server {
	t.Helper()
	store := memory.New()
	store.AddEvent(booking.Event{ID: "e1", Name: "Concert"}, seatIDs...)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := httptest.NewServer(httpapi.NewHandler(store, memory.NewIdempotency(), logger))
	t.Cleanup(srv.Close)
	return srv
}

func postBooking(t *testing.T, client *http.Client, url, body string) *http.Response {
	t.Helper()
	resp, err := client.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Errorf("POST %s: %v", url, err)
		return nil
	}
	return resp
}

func TestCreateBooking(t *testing.T) {
	tests := []struct {
		name       string
		eventID    string
		body       string
		prebook    bool
		wantStatus int
		wantCode   string
	}{
		{name: "success", eventID: "e1", body: `{"seat_id":"A1","user_id":"alice"}`, wantStatus: http.StatusCreated},
		{name: "seat taken", eventID: "e1", body: `{"seat_id":"A1","user_id":"bob"}`, prebook: true, wantStatus: http.StatusConflict, wantCode: "seat_taken"},
		{name: "unknown event", eventID: "nope", body: `{"seat_id":"A1","user_id":"alice"}`, wantStatus: http.StatusNotFound, wantCode: "not_found"},
		{name: "unknown seat", eventID: "e1", body: `{"seat_id":"Z9","user_id":"alice"}`, wantStatus: http.StatusNotFound, wantCode: "not_found"},
		{name: "missing seat_id", eventID: "e1", body: `{"user_id":"alice"}`, wantStatus: http.StatusBadRequest, wantCode: "invalid_request"},
		{name: "missing user_id", eventID: "e1", body: `{"seat_id":"A1"}`, wantStatus: http.StatusBadRequest, wantCode: "invalid_request"},
		{name: "malformed JSON", eventID: "e1", body: `{"seat_id":`, wantStatus: http.StatusBadRequest, wantCode: "invalid_request"},
		{name: "unknown field", eventID: "e1", body: `{"seat_id":"A1","user_id":"a","x":1}`, wantStatus: http.StatusBadRequest, wantCode: "invalid_request"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newTestServer(t, "A1")
			url := fmt.Sprintf("%s/events/%s/bookings", srv.URL, tt.eventID)
			if tt.prebook {
				postBooking(t, srv.Client(), url, `{"seat_id":"A1","user_id":"alice"}`).Body.Close()
			}

			resp := postBooking(t, srv.Client(), url, tt.body)
			defer resp.Body.Close()

			if resp.StatusCode != tt.wantStatus {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tt.wantStatus)
			}
			if tt.wantCode == "" {
				return
			}
			var body struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatalf("decode error body: %v", err)
			}
			if body.Error.Code != tt.wantCode {
				t.Errorf("error code = %q, want %q", body.Error.Code, tt.wantCode)
			}
		})
	}
}

func TestGetBookingRoundTrip(t *testing.T) {
	srv := newTestServer(t, "A1")

	resp := postBooking(t, srv.Client(), srv.URL+"/events/e1/bookings", `{"seat_id":"A1","user_id":"alice"}`)
	defer resp.Body.Close()
	var created struct {
		ID string `json:"booking_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}

	got, err := srv.Client().Get(srv.URL + "/bookings/" + created.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer got.Body.Close()
	if got.StatusCode != http.StatusOK {
		t.Fatalf("GET booking status = %d, want 200", got.StatusCode)
	}

	missing, err := srv.Client().Get(srv.URL + "/bookings/nope")
	if err != nil {
		t.Fatal(err)
	}
	defer missing.Body.Close()
	if missing.StatusCode != http.StatusNotFound {
		t.Errorf("GET missing booking status = %d, want 404", missing.StatusCode)
	}
}

func TestListSeats(t *testing.T) {
	srv := newTestServer(t, "A2", "A1")
	postBooking(t, srv.Client(), srv.URL+"/events/e1/bookings", `{"seat_id":"A1","user_id":"alice"}`).Body.Close()

	resp, err := srv.Client().Get(srv.URL + "/events/e1/seats")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	var seats []struct {
		ID     string `json:"seat_id"`
		Status string `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&seats); err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(seats)
	want := "[{A1 booked} {A2 available}]"
	if got != want {
		t.Errorf("seats = %s, want %s", got, want)
	}
}

func TestConcurrentBookingOverHTTP(t *testing.T) {
	const buyers = 100
	srv := newTestServer(t, "A1")
	url := srv.URL + "/events/e1/bookings"

	var (
		wg        sync.WaitGroup
		created   atomic.Int64
		conflicts atomic.Int64
		start     = make(chan struct{})
	)
	for i := range buyers {
		wg.Go(func() {
			<-start
			resp := postBooking(t, srv.Client(), url, fmt.Sprintf(`{"seat_id":"A1","user_id":"user-%d"}`, i))
			if resp == nil {
				return
			}
			defer resp.Body.Close()
			switch resp.StatusCode {
			case http.StatusCreated:
				created.Add(1)
			case http.StatusConflict:
				conflicts.Add(1)
			default:
				t.Errorf("unexpected status %d", resp.StatusCode)
			}
		})
	}
	close(start)
	wg.Wait()

	if got := created.Load(); got != 1 {
		t.Errorf("201 responses = %d, want exactly 1", got)
	}
	if got := conflicts.Load(); got != buyers-1 {
		t.Errorf("409 responses = %d, want %d", got, buyers-1)
	}
}
