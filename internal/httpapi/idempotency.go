package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"

	"ticketing-api/internal/booking"
)

const (
	idempotencyKeyHeader = "Idempotency-Key"
	replayedHeader       = "Idempotent-Replayed"
	maxIdempotencyKeyLen = 255
)

type captureWriter struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (c *captureWriter) WriteHeader(status int) {
	c.status = status
	c.ResponseWriter.WriteHeader(status)
}

func (c *captureWriter) Write(p []byte) (int, error) {
	c.body.Write(p)
	return c.ResponseWriter.Write(p)
}

func (s *Server) idempotent(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, err := requireUser(r)
		if err != nil {
			writeError(w, r, err)
			return
		}
		key := r.Header.Get(idempotencyKeyHeader)
		if key == "" || len(key) > maxIdempotencyKeyLen {
			writeError(w, r, invalid("%s header is required (max %d chars)", idempotencyKeyHeader, maxIdempotencyKeyLen))
			return
		}

		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		if err != nil {
			writeError(w, r, invalid("read body: %v", err))
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))

		stored, err := s.idem.Claim(r.Context(), userID, key, requestHash(r, body))
		if err != nil {
			writeError(w, r, err)
			return
		}
		if stored != nil {
			w.Header().Set(replayedHeader, "true")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(stored.Status)
			w.Write(stored.Body)
			return
		}

		rec := &captureWriter{ResponseWriter: w, status: http.StatusOK}
		next(rec, r)

		s.finishIdempotentRequest(r, userID, key, rec)
	}
}

func (s *Server) finishIdempotentRequest(r *http.Request, userID, key string, rec *captureWriter) {
	ctx := context.WithoutCancel(r.Context())
	log := loggerFrom(ctx)

	if rec.status >= http.StatusInternalServerError {
		if err := s.idem.Abandon(ctx, userID, key); err != nil {
			log.Error("abandon idempotency key", "err", err)
		}
		return
	}

	resp := booking.StoredResponse{Status: rec.status}
	if rec.body.Len() > 0 {
		resp.Body = rec.body.Bytes()
	}
	if err := s.idem.Complete(ctx, userID, key, resp); err != nil {
		log.Error("complete idempotency key", "err", err)
	}
}

func requestHash(r *http.Request, body []byte) string {
	h := sha256.New()
	io.WriteString(h, r.Method+" "+r.URL.Path+"\n")
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}
