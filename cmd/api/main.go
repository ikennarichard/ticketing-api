package main

import (
	"log/slog"
	"net/http"
	"os"

	"ticketing-api/internal/booking"
	"ticketing-api/internal/httpapi"
	"ticketing-api/internal/store/memory"
)

const addr = ":8080"

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	store := memory.New()
	store.AddEvent(booking.Event{ID: "e1", Name: "Demo Concert"}, "A1", "A2", "A3", "B1", "B2", "B3")

	logger.Info("starting api", "addr", addr)
	if err := http.ListenAndServe(addr, httpapi.NewHandler(store, logger)); err != nil {
		logger.Error("server stopped", "err", err)
		os.Exit(1)
	}
}
