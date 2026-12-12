package memory_test

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"ticketing-api/internal/booking"
	"ticketing-api/internal/store/memory"
)

func BenchmarkBookParallel(b *testing.B) {
	for _, events := range []int{1, 100} {
		b.Run(fmt.Sprintf("events=%d", events), func(b *testing.B) {
			s := memory.New()
			seatIDs := make([]string, 100)
			for i := range seatIDs {
				seatIDs[i] = fmt.Sprintf("S%d", i)
			}
			for e := range events {
				s.AddEvent(booking.Event{ID: fmt.Sprintf("e%d", e)}, seatIDs...)
			}

			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					eventID := fmt.Sprintf("e%d", rand.IntN(events))
					seatID := seatIDs[rand.IntN(len(seatIDs))]
					_, _ = s.Book(b.Context(), eventID, seatID, "u")
				}
			})
		})
	}
}
