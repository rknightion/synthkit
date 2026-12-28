// SPDX-License-Identifier: AGPL-3.0-only

package httpretry_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/ha"
	"github.com/rknightion/synthkit/internal/operationalerr"
	"github.com/rknightion/synthkit/internal/pushhook"
	native "github.com/rknightion/synthkit/internal/sigil"
	"github.com/rknightion/synthkit/internal/sink/faro"
	"github.com/rknightion/synthkit/internal/sink/httpretry"
	"github.com/rknightion/synthkit/internal/sink/loki"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	"github.com/rknightion/synthkit/internal/sink/promrw"
	"github.com/rknightion/synthkit/internal/sink/pyroscope"
	"github.com/rknightion/synthkit/internal/sink/sigil"
)

func TestSinkTerminalRetry(t *testing.T) {
	for _, name := range []string{"promrw", "loki", "pyroscope", "faro", "otlp", "sigil", "ratings"} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if calls.Add(1) == 1 {
					w.WriteHeader(http.StatusTooManyRequests)
					return
				}
				panic(http.ErrAbortHandler) // disconnect without a response
			}))
			defer srv.Close()
			var events []pushhook.Event
			observe := func(_ context.Context, e pushhook.Event) { events = append(events, e) }
			d := httpretry.Delivery{Gate: ha.AlwaysLeader{}, HTTPTimeout: 2 * time.Second, RetryMaxElapsed: 200 * time.Millisecond}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var err error
			switch name {
			case "promrw":
				s := promrw.New(srv.URL, "", "", false, nil)
				s.Observe = observe
				s.SetDelivery(d)
				err = s.Write(ctx, []promrw.Series{{Name: "up"}})
			case "loki":
				s := loki.New(srv.URL, "", "", false)
				s.Observe = observe
				s.SetDelivery(d)
				err = s.Write(ctx, []loki.Stream{{Lines: []loki.Line{{Body: "fixture"}}}})
			case "pyroscope":
				s := pyroscope.New(srv.URL, "", "", false)
				s.Observe = observe
				s.SetDelivery(d)
				err = s.Write(ctx, []pyroscope.Series{{}})
			case "faro":
				s := faro.New(srv.URL, "fixture", false)
				s.Observe = observe
				s.SetDelivery(d)
				err = s.Write(ctx, []faro.Payload{{Meta: faro.Meta{Session: faro.Session{ID: "fixture"}}, Events: []faro.Event{{}}}})
			case "otlp":
				s := otlp.New(srv.URL, "", "", false)
				s.Observe = observe
				s.SetDelivery(d)
				err = s.Write(ctx, []otlp.Resource{{Spans: []otlp.Span{{TraceID: "11111111111111111111111111111111", SpanID: "1111111111111111"}}}})
			case "sigil":
				s, e := sigil.New(srv.URL, "", "", false)
				if e != nil {
					t.Fatal(e)
				}
				s.Observe = observe
				s.SetDelivery(d)
				err = s.Write(ctx, []native.Export{{Generations: []native.Generation{{ID: "fixture"}}}})
			case "ratings":
				s, e := sigil.NewRatings(srv.URL, "", "")
				if e != nil {
					t.Fatal(e)
				}
				s.Observe = observe
				s.SetDelivery(d)
				err = s.WriteConversationRating(ctx, "fixture", native.ConversationRatingInput{RatingID: "fixture", Rating: native.ConversationRatingValueGood})
			}
			if calls.Load() < 2 || len(events) != 1 {
				t.Fatalf("requests=%d observations=%d err=%v", calls.Load(), len(events), err)
			}
			if got := operationalerr.CodeOf(err); got != operationalerr.CodeTransport || events[0].Status != 0 || events[0].ErrorCode != operationalerr.CodeTransport {
				t.Fatalf("after 429 then disconnect: returned %s, observed %d/%s, want transport and 0/transport", got, events[0].Status, events[0].ErrorCode)
			}
		})
	}
}
