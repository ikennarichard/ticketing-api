package httpapi

import (
	"context"
	"crypto/rand"
	"log/slog"
	"net/http"
	"time"
)

type loggerKey struct{}

type outcomeKey struct{}

type outcome struct {
	errCode string
}

const requestIDHeader = "X-Request-ID" // a custom header to track requests across services

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

func withRequestLogging(base *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		id := r.Header.Get(requestIDHeader)
		if id == "" {
			id = rand.Text()
		}
		w.Header().Set(requestIDHeader, id)

		log := base.With("request_id", id, "method", r.Method, "path", r.URL.Path)
		out := &outcome{}
		ctx := context.WithValue(r.Context(), loggerKey{}, log)
		ctx = context.WithValue(ctx, outcomeKey{}, out)

		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r.WithContext(ctx))

		attrs := []any{"status", rec.status, "duration_ms", time.Since(start).Milliseconds()}
		if out.errCode != "" {
			attrs = append(attrs, "code", out.errCode)
		}
		log.Info("request", attrs...)
	})
}
