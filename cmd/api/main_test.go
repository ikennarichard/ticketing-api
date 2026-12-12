package main

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestGracefulShutdownFinishesInFlightRequest(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	requestStarted := make(chan struct{})
	releaseRequest := make(chan struct{})
	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(requestStarted)
		<-releaseRequest
		w.WriteHeader(http.StatusOK)
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	serveDone := make(chan error, 1)
	go func() {
		serveDone <- serve(ctx, newServer(slow, logger), ln, logger)
	}()

	url := "http://" + ln.Addr().String()
	respStatus := make(chan int, 1)
	go func() {
		resp, err := http.Get(url)
		if err != nil {
			t.Errorf("in-flight request: %v", err)
			respStatus <- 0
			return
		}
		resp.Body.Close()
		respStatus <- resp.StatusCode
	}()

	<-requestStarted
	cancel()

	select {
	case err := <-serveDone:
		t.Fatalf("serve returned before in-flight request finished: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	close(releaseRequest)

	if got := <-respStatus; got != http.StatusOK {
		t.Errorf("in-flight request status = %d, want 200", got)
	}
	select {
	case err := <-serveDone:
		if err != nil {
			t.Errorf("serve() = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not return after shutdown")
	}

	if _, err := http.Get(url); err == nil {
		t.Error("server still accepting requests after shutdown")
	}
}
