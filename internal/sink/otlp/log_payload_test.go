// SPDX-License-Identifier: AGPL-3.0-only

package otlp

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/ha"
	"github.com/rknightion/synthkit/internal/operationalerr"
	"github.com/rknightion/synthkit/internal/pushhook"
	"github.com/rknightion/synthkit/internal/pushstatus"
	"github.com/rknightion/synthkit/internal/sink/httpretry"
	"github.com/rknightion/synthkit/internal/sink/internal/gzipbody"
	"github.com/rknightion/synthkit/internal/sink/queue"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/proto"
)

func payloadFixture() []LogResource {
	ts := time.Unix(1730000000, 123)
	first := LogResource{Attrs: map[string]any{"blueprint": "example-a", "service.name": "example"}, Scope: Scope{Name: "test.scope", Version: "0.1"}}
	for i := range 9 {
		first.Records = append(first.Records, LogRecord{
			Time: ts.Add(time.Duration(i)), ObservedTime: ts.Add(time.Minute),
			EventName: fmt.Sprintf("example.event.%d", i), Severity: SeverityInfo,
			BodyMap: map[string]any{"message": strings.Repeat("example", 18), "ordinal": i},
			Attrs:   map[string]any{"test.ordinal": i},
		})
	}
	last := LogResource{Attrs: map[string]any{"blueprint": "example-b"}, Records: []LogRecord{{Time: ts, Body: "last"}}}
	return []LogResource{first, last}
}

func payloadReceiver(t *testing.T, capBytes int, respond func(http.ResponseWriter, int)) (*LogsSink, func() [][]byte, *[]pushhook.Event) {
	t.Helper()
	var mu sync.Mutex
	var bodies [][]byte
	var observed []pushhook.Event
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(io.LimitReader(req.Body, int64(capBytes)+1))
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		bodies = append(bodies, body)
		if len(body) > capBytes {
			t.Errorf("request %d: gzip length exceeds %d", len(bodies), capBytes)
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer zr.Close()
		n, err := io.Copy(io.Discard, io.LimitReader(zr, int64(capBytes)+1))
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if n > int64(capBytes) {
			t.Errorf("request %d: decoded length exceeds %d", len(bodies), capBytes)
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		if respond != nil {
			respond(w, len(bodies))
		}
	}))
	t.Cleanup(srv.Close)
	s := NewLogs(srv.URL, "", "", false)
	s.maxPayloadBytes = capBytes
	s.Observe = func(_ context.Context, e pushhook.Event) { observed = append(observed, e) }
	return s, func() [][]byte {
		mu.Lock()
		defer mu.Unlock()
		return append([][]byte(nil), bodies...)
	}, &observed
}

func TestLogsPayloadKeepsLegacySmallBytes(t *testing.T) {
	resources := []LogResource{{
		CollectorProfile: "offline-only", Attrs: map[string]any{"blueprint": "example"}, Scope: Scope{Name: "test.scope", Version: "0.1"},
		Records: []LogRecord{{Body: "hello", Time: time.Unix(10, 20), Severity: SeverityInfo, EventName: "example.event"}},
	}, {}}
	// Captured from the legacy encoder, using one attribute so unspecified map
	// iteration order is not asserted. Compress with the buffered BestSpeed encoder.
	raw, err := hex.DecodeString("0a630a180a160a09626c75657072696e7412090a076578616d706c6512470a110a0a746573742e73636f70651203302e3112320914e40b540200000010091a04494e464f2a070a0568656c6c6f5914e40b5402000000620d6578616d706c652e6576656e740a040a001200")
	if err != nil {
		t.Fatal(err)
	}
	want, err := gzipbody.Encode(raw)
	if err != nil {
		t.Fatal(err)
	}
	s, received, observed := payloadReceiver(t, 640, nil)
	if err := s.Write(t.Context(), resources); err != nil {
		t.Fatal(err)
	}
	bodies := received()
	if len(bodies) != 1 || !bytes.Equal(bodies[0], want) {
		t.Fatalf("small request changed: POSTs=%d, want one POST with legacy bytes", len(bodies))
	}
	if len(*observed) != 1 || (*observed)[0].Items != 1 || (*observed)[0].Blueprint != "example" {
		t.Fatalf("small request observation changed: %+v", *observed)
	}
}

func TestLogsPayloadBoundGroupsRecords(t *testing.T) {
	const capBytes = 640
	resources := payloadFixture()
	// The normal uncut request is the oracle for full field fidelity. Normalise only
	// the top-level resource attribute order, which is unspecified in the legacy encoder.
	uncut, uncutReceived, _ := payloadReceiver(t, 4096, nil)
	if err := uncut.Write(t.Context(), resources); err != nil || len(uncutReceived()) != 1 {
		t.Fatalf("uncut oracle: err=%v POSTs=%d", err, len(uncutReceived()))
	}
	want := decodeResourceLogs(t, uncutReceived()[0])
	s, received, observed := payloadReceiver(t, capBytes, nil)
	if err := s.Write(t.Context(), resources); err != nil {
		t.Fatalf("Write: %v", err)
	}
	bodies := received()
	if len(bodies) < 2 || len(*observed) != len(bodies) {
		t.Fatalf("POSTs=%d observations=%d, want multiple matched POSTs", len(bodies), len(*observed))
	}
	resource, offset := 0, 0
	grouped := false
	for i, body := range bodies {
		if resource >= len(resources) {
			t.Fatalf("request %d: unexpected POST after all records", i)
		}
		blueprint, _ := resources[resource].Attrs["blueprint"].(string)
		items := 0
		for _, block := range decodeResourceLogs(t, body) {
			if resource >= len(want) || len(block.GetScopeLogs()) != 1 {
				t.Fatalf("request %d: unexpected block or scope count", i)
			}
			original := want[resource]
			for _, rl := range []*logspb.ResourceLogs{original, block} {
				attrs := rl.GetResource().GetAttributes()
				if len(attrs) == 2 && attrs[0].GetKey() > attrs[1].GetKey() {
					attrs[0], attrs[1] = attrs[1], attrs[0]
				}
			}
			scope := block.GetScopeLogs()[0]
			wantScope := original.GetScopeLogs()[0]
			if !proto.Equal(block.GetResource(), original.GetResource()) || !proto.Equal(scope.GetScope(), wantScope.GetScope()) {
				t.Fatalf("request %d: resource %d attrs or scope changed", i, resource)
			}
			recs := scope.GetLogRecords()
			if len(recs) == 0 || len(recs) > len(wantScope.GetLogRecords())-offset {
				t.Fatalf("request %d: unexpected resource %d record count %d", i, resource, len(recs))
			}
			grouped = grouped || len(recs) > 1
			for j, rec := range recs {
				if !proto.Equal(rec, wantScope.GetLogRecords()[offset+j]) {
					t.Fatalf("request %d: record %d in resource %d changed or moved", i, offset+j, resource)
				}
			}
			items += len(recs)
			offset += len(recs)
			if offset == len(wantScope.GetLogRecords()) {
				resource, offset = resource+1, 0
			}
		}
		ev := (*observed)[i]
		if ev.Items != items || ev.Bytes != len(body) || ev.Blueprint != blueprint || ev.Acknowledgement.Status != pushhook.AckAccepted || ev.Acknowledgement.Accepted != int64(items) || ev.Acknowledgement.Expected != int64(items) {
			t.Fatalf("request %d: %d on-wire records, %d gzip bytes, observation %+v", i, items, len(body), ev)
		}
	}
	if resource != len(want) || offset != 0 || !grouped {
		t.Fatalf("records not fully delivered in grouped parts: resource=%d offset=%d grouped=%v", resource, offset, grouped)
	}
}

func TestLogsPayloadRecordCeilingAcrossGroups(t *testing.T) {
	const byteLimit = 32_000_000
	for _, total := range []int{2999, 3000, 3001} {
		t.Run(fmt.Sprint(total), func(t *testing.T) {
			resources := []LogResource{
				{Attrs: map[string]any{"blueprint": "example-a"}, Scope: Scope{Name: "test.first", Version: "0.1"}},
				{Attrs: map[string]any{"blueprint": "example-a"}, Scope: Scope{Name: "test.empty", Version: "0.2"}},
				{Attrs: map[string]any{"blueprint": "example-a"}, Scope: Scope{Name: "test.second", Version: "0.3"}},
				{Attrs: map[string]any{"blueprint": "example-b"}, Scope: Scope{Name: "test.third", Version: "0.4"}},
			}
			event := func(i int) string { return fmt.Sprintf("example.event.%04d", i) }
			body := func(i int) string { return fmt.Sprintf("record %04d", i) }
			for i := range total {
				group := 3
				if i < 1499 {
					group = 0
				} else if i < 1999 {
					group = 2
				}
				resources[group].Records = append(resources[group].Records, LogRecord{EventName: event(i), Body: body(i)})
			}
			s, received, observed := payloadReceiver(t, byteLimit, nil)
			if err := s.Write(t.Context(), resources); err != nil {
				t.Fatal(err)
			}
			posts := received()
			wantCounts := [][]int{{1499, 0, 500, min(total, 3000) - 1999}}
			if total > 3000 {
				wantCounts = append(wantCounts, []int{1})
			}
			if len(posts) != len(wantCounts) || len(*observed) != len(wantCounts) {
				t.Fatalf("%d records: got %d POSTs and %d outcomes, want %d POSTs and outcomes", total, len(posts), len(*observed), len(wantCounts))
			}
			ordinal := 0
			for i, post := range posts {
				groups := decodeResourceLogs(t, post)
				if len(groups) != len(wantCounts[i]) {
					t.Fatalf("POST %d: got %d groups, want %d", i, len(groups), len(wantCounts[i]))
				}
				start := ordinal
				firstGroup := 0
				if i == 1 {
					firstGroup = 3 // the suffix repeats the split group's framing
				}
				for j, group := range groups {
					want := resources[firstGroup+j]
					attrs := group.GetResource().GetAttributes()
					scopes := group.GetScopeLogs()
					if len(attrs) != 1 || attrs[0].GetKey() != "blueprint" || attrs[0].GetValue().GetStringValue() != want.Attrs["blueprint"] || len(scopes) != 1 ||
						!proto.Equal(scopes[0].GetScope(), &commonpb.InstrumentationScope{Name: want.Scope.Name, Version: want.Scope.Version}) {
						t.Fatalf("POST %d group %d: resource or scope changed", i, j)
					}
					records := scopes[0].GetLogRecords()
					if len(records) != wantCounts[i][j] {
						t.Fatalf("POST %d group %d: got %d records, want %d", i, j, len(records), wantCounts[i][j])
					}
					for _, record := range records {
						if record.GetEventName() != event(ordinal) || record.GetBody().GetStringValue() != body(ordinal) {
							t.Fatalf("POST %d group %d: record %d changed or moved: %v", i, j, ordinal, record)
						}
						ordinal++
					}
				}
				count := ordinal - start
				ev := (*observed)[i]
				if ev.Status != http.StatusOK || ev.Items != count || ev.Bytes != len(post) || ev.Blueprint != resources[firstGroup].Attrs["blueprint"] ||
					ev.Acknowledgement != (pushhook.Acknowledgement{Status: pushhook.AckAccepted, Unit: "log_records", Expected: int64(count), Accepted: int64(count)}) {
					t.Fatalf("POST %d: want receipt for %d records and %d gzip bytes, got %+v", i, count, len(post), ev)
				}
			}
			if ordinal != total {
				t.Fatalf("decoded %d records, want %d", ordinal, total)
			}
		})
	}
}

func TestLogsPayloadStopsAfterSecondPostFails(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		ack    pushhook.AckStatus
	}{
		{"413", http.StatusRequestEntityTooLarge, pushhook.AckUnknown},
		{"partial", http.StatusOK, pushhook.AckPartial},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, received, observed := payloadReceiver(t, 640, func(w http.ResponseWriter, n int) {
				if n != 2 {
					return
				}
				w.WriteHeader(tc.status)
				if tc.ack == pushhook.AckPartial {
					_, _ = io.WriteString(w, `{"partialSuccess":{"rejectedLogRecords":"1"}}`)
				}
			})
			err := s.Write(t.Context(), payloadFixture())
			if operationalerr.CodeOf(err) != operationalerr.CodeRejected {
				t.Fatalf("Write = %v, want rejection", err)
			}
			bodies := received()
			if len(bodies) != 2 || len(*observed) != 2 {
				t.Fatalf("POSTs=%d observations=%d, want only accepted prefix and failing POST", len(bodies), len(*observed))
			}
			first, second := (*observed)[0], (*observed)[1]
			if first.Acknowledgement.Status != pushhook.AckAccepted || second.Status != tc.status || second.Acknowledgement.Status != tc.ack {
				t.Fatalf("unexpected outcomes: %+v, %+v", first, second)
			}
			offset := 0
			for i, body := range bodies {
				records := decodeResourceLogs(t, body)[0].GetScopeLogs()[0].GetLogRecords()
				if len(records) != (*observed)[i].Items || len(records) < 2 {
					t.Fatalf("POST %d has %d grouped records, observation %+v", i, len(records), (*observed)[i])
				}
				for _, r := range records {
					if want := fmt.Sprintf("example.event.%d", offset); r.GetEventName() != want {
						t.Fatalf("POST %d sent %s, want %s (accepted prefix not replayed)", i, r.GetEventName(), want)
					}
					offset++
				}
			}
			if tc.ack == pushhook.AckPartial && (second.Acknowledgement.Rejected != 1 || second.Acknowledgement.Accepted != int64(second.Items-1)) {
				t.Fatalf("partial ack did not use POST record count: %+v", second)
			}
		})
	}
}

func TestLogsPayloadUncutRetryCountsOneOutcome(t *testing.T) {
	s, received, observed := payloadReceiver(t, 4096, func(w http.ResponseWriter, n int) {
		if n == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	s.SetDelivery(httpretry.Delivery{Gate: ha.AlwaysLeader{}, HTTPTimeout: time.Second, RetryMaxElapsed: 100 * time.Millisecond})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := s.Write(ctx, payloadFixture()); err != nil {
		t.Fatal(err)
	}
	bodies := received()
	if len(bodies) != 2 || !bytes.Equal(bodies[0], bodies[1]) {
		t.Fatalf("want two POSTs of the same admitted body, got %d", len(bodies))
	}
	if len(*observed) != 1 {
		t.Fatalf("two POSTs from one retry series produced %d outcomes, want one", len(*observed))
	}
	ev := (*observed)[0]
	if ev.Status != http.StatusOK || ev.Items != 10 || ev.Bytes != len(bodies[0]) || ev.ErrorCode != operationalerr.CodeNone ||
		ev.Acknowledgement != (pushhook.Acknowledgement{Status: pushhook.AckAccepted, Unit: "log_records", Expected: 10, Accepted: 10}) {
		t.Fatalf("unexpected terminal outcome: %+v", ev)
	}
}

func TestLogsPayloadGateRefusalDoesNotCountSubmission(t *testing.T) {
	s, received, observed := payloadReceiver(t, 640, nil)
	gate := ha.NewGate() // Standby; it never admits Delivery.
	s.SetDelivery(httpretry.Delivery{Gate: gate, HTTPTimeout: time.Second})
	store := pushstatus.NewStore()
	store.ConfigureLanes([]pushstatus.LaneConfig{{Name: "otlplogs"}})
	record, fold := s.Observe, store.Observer()
	s.Observe = func(ctx context.Context, ev pushhook.Event) {
		record(ctx, ev)
		fold(ctx, ev)
	}
	if err := s.Write(t.Context(), payloadFixture()); !errors.Is(err, ha.ErrNotLeader) {
		t.Fatalf("Write = %v, want gate refusal", err)
	}
	if len(received()) != 0 || len(*observed) != 1 {
		t.Fatalf("POSTs=%d events=%+v, want no POST and one failure", len(received()), *observed)
	}
	ev := (*observed)[0]
	if ev.Items != 0 || ev.Bytes != 0 || ev.Status != 0 || ev.Acknowledgement.Sanitized().Status != pushhook.AckUnknown {
		t.Fatalf("refused body was counted as submitted: %+v", ev)
	}
	if st := store.Snapshot()[0]; st.Pushes != 0 || st.Failures != 0 || st.LastAttemptMs != 0 || st.LastSuccessMs != 0 || st.TotalItems != 0 {
		t.Fatalf("gate refusal changed request accounting: %+v", st)
	}
	if lane := store.SnapshotLanes()[0]; lane.Attempted || lane.LiveReady || lane.State != pushstatus.LaneError {
		t.Fatalf("gate refusal must fail readiness without a request attempt: %+v", lane)
	}
}

type revokeAfterDelivery struct{ *ha.Gate }

func (g revokeAfterDelivery) Do(ctx context.Context, op ha.Operation, fn func(context.Context) error) error {
	err := g.Gate.Do(ctx, op, fn)
	g.Revoke() // after the admitted request finished processing its response
	return err
}

func TestLogsPayloadRefusedRetryKeepsLastSubmittedResponse(t *testing.T) {
	s, received, observed := payloadReceiver(t, 4096, func(w http.ResponseWriter, _ int) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	gate := ha.NewGate()
	if err := gate.Activate(t.Context(), func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.Revoke)
	s.SetDelivery(httpretry.Delivery{Gate: revokeAfterDelivery{gate}, HTTPTimeout: time.Second, RetryMaxElapsed: 100 * time.Millisecond})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := s.Write(ctx, payloadFixture()); !errors.Is(err, ha.ErrNotLeader) {
		t.Fatalf("Write = %v, want terminal retry refusal", err)
	}
	bodies := received()
	if len(bodies) != 1 || len(*observed) != 1 {
		t.Fatalf("POSTs=%d outcomes=%+v, want one submitted body and no second request outcome", len(bodies), *observed)
	}
	ev := (*observed)[0]
	if ev.Status != http.StatusServiceUnavailable || ev.IncompleteWrite || ev.Items != 10 || ev.Bytes != len(bodies[0]) ||
		ev.Acknowledgement.Sanitized().Status != pushhook.AckUnknown || ev.ErrorCode != operationalerr.CodeInternal {
		t.Fatalf("retry refusal replaced the last actual HTTP outcome or hid the terminal error: %+v", ev)
	}
}

func TestLogsPayloadRetryObservesOnlyItsPart(t *testing.T) {
	s, received, observed := payloadReceiver(t, 640, func(w http.ResponseWriter, n int) {
		if n == 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	s.SetDelivery(httpretry.Delivery{Gate: ha.AlwaysLeader{}, HTTPTimeout: time.Second, RetryMaxElapsed: 400 * time.Millisecond})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := s.Write(ctx, payloadFixture()); err != nil {
		t.Fatal(err)
	}
	bodies := received()
	if len(bodies) < 4 || len(*observed) != len(bodies)-1 {
		t.Fatalf("POSTs=%d observations=%d, want one terminal outcome per part", len(bodies), len(*observed))
	}
	if bytes.Equal(bodies[0], bodies[1]) || !bytes.Equal(bodies[1], bodies[2]) || bytes.Equal(bodies[2], bodies[3]) {
		t.Fatal("retry changed its part or replayed the accepted prefix")
	}
	total := 0
	for i, body := range append(bodies[:1:1], bodies[2:]...) {
		ev := (*observed)[i]
		items := 0
		for _, block := range decodeResourceLogs(t, body) {
			items += len(block.GetScopeLogs()[0].GetLogRecords())
		}
		total += ev.Items
		if ev.Status != http.StatusOK || ev.Items != items || ev.Bytes != len(body) || ev.ErrorCode != operationalerr.CodeNone ||
			ev.Acknowledgement != (pushhook.Acknowledgement{Status: pushhook.AckAccepted, Unit: "log_records", Expected: int64(items), Accepted: int64(items)}) {
			t.Fatalf("part %d: want HTTP 200, %d records, %d gzip bytes; observation %+v", i, items, len(body), ev)
		}
	}
	if total != 10 {
		t.Fatalf("counted %d log records across terminal outcomes, want 10", total)
	}
}

func TestLogsPayloadKeepsAttemptBodiesImmutable(t *testing.T) {
	// A RoundTripper may still hold the request body after returning a response.
	// Force the preflight cache to fill, then read all bodies after Write returns.
	resources := payloadFixture()[:1]
	records := resources[0].Records
	for i := range 27 {
		rec := records[i%len(records)]
		rec.EventName = fmt.Sprintf("example.late.%d", i)
		resources[0].Records = append(resources[0].Records, rec)
	}
	s := NewLogs("http://example.invalid", "", "", false)
	s.maxPayloadBytes = 640
	var bodies []io.ReadCloser
	s.eg.hc.Transport = ackRoundTripper(func(r *http.Request) (*http.Response, error) {
		bodies = append(bodies, r.Body)
		t.Cleanup(func() { _ = r.Body.Close() })
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})
	if err := s.Write(t.Context(), resources); err != nil {
		t.Fatal(err)
	}
	i := 0
	for _, body := range bodies {
		wire, err := io.ReadAll(body)
		if err != nil {
			t.Fatal(err)
		}
		for _, record := range decodeResourceLogs(t, wire)[0].GetScopeLogs()[0].GetLogRecords() {
			if i >= len(resources[0].Records) || record.GetEventName() != resources[0].Records[i].EventName {
				t.Fatalf("delayed body %d changed: %s", i, record.GetEventName())
			}
			i++
		}
	}
	if i != len(resources[0].Records) {
		t.Fatalf("delayed bodies carried %d records, want %d", i, len(resources[0].Records))
	}
}

func TestLogsPayloadPreflightsImpossibleTail(t *testing.T) {
	for _, tc := range []struct {
		name      string
		limit     int
		resources []LogResource
	}{
		{"decoded", 640, append(payloadFixture(), LogResource{Records: []LogRecord{{Body: strings.Repeat("x", 640)}}})},
		// Each empty envelope fits both ceilings. The final record fits decoded, but
		// gzip framing alone is enough to make it too large at this test ceiling.
		{"gzip", 40, []LogResource{{}, {}, {}, {}, {}, {}, {}, {}, {Records: []LogRecord{{Body: "incompressible-example"}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, received, observed := payloadReceiver(t, tc.limit, nil)
			err := s.Write(t.Context(), tc.resources)
			if err == nil || !strings.Contains(err.Error(), tc.name+" limit") {
				t.Fatalf("Write = %v, want explicit %s limit error", err, tc.name)
			}
			if got := len(received()); got != 0 || len(*observed) != 1 || !(*observed)[0].IncompleteWrite || (*observed)[0].Bytes != 0 || (*observed)[0].Items != 0 {
				t.Fatalf("local rejection: %d POSTs, observations %+v; want only a status failure", got, *observed)
			}
		})
	}
}

func TestLogsPayloadGzipExpansionSplitsBeforeSending(t *testing.T) {
	const limit = 40
	resources := []LogResource{{Records: []LogRecord{{Body: "a"}, {Body: "b"}, {Body: "c"}}}}
	s, received, observed := payloadReceiver(t, limit, nil)
	if err := s.Write(t.Context(), resources); err != nil {
		t.Fatal(err)
	}
	bodies := received()
	if len(bodies) < 2 || len(*observed) != len(bodies) {
		t.Fatalf("POSTs=%d observations=%d, want gzip expansion to force splitting", len(bodies), len(*observed))
	}
	var records strings.Builder
	for _, body := range bodies {
		for _, record := range decodeResourceLogs(t, body)[0].GetScopeLogs()[0].GetLogRecords() {
			records.WriteString(record.GetBody().GetStringValue())
		}
	}
	if got := records.String(); got != "abc" {
		t.Fatalf("split records = %q, want abc", got)
	}
}

func TestLogsPayloadDeadlineAfterAcceptedPrefixFailsReadiness(t *testing.T) {
	const sink = "otlplogs"
	s, received, _ := payloadReceiver(t, 640, nil)
	store := pushstatus.NewStore()
	store.ConfigureLanes([]pushstatus.LaneConfig{{Name: sink, RequestDriven: true}})
	gate := ha.NewGate()
	if err := gate.Activate(t.Context(), func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.Revoke)
	s.SetDelivery(httpretry.Delivery{Gate: gate, HTTPTimeout: time.Second})
	observe := store.Observer()
	var first bool
	s.Observe = func(ctx context.Context, ev pushhook.Event) {
		observe(ctx, ev)
		if !first && ev.Acknowledgement.Status == pushhook.AckAccepted {
			first = true
			// Synchronise on a real protocol acknowledgement, then let the whole
			// write expire before the sender can advance to the next part.
			<-ctx.Done()
		}
	}
	bounded := ha.Bounded{Gate: gate, Timeout: 750 * time.Millisecond, Margin: time.Second, Crash: func() { panic("delivery did not join") }}
	q := queue.New(queue.Options{Shards: 1, Capacity: 2, BatchMax: 2, Deadline: time.Hour, Sink: sink},
		func(ctx context.Context, batch []LogResource) error {
			return bounded.Run(ctx, ha.Delivery, func(ctx context.Context) error { return s.Write(ctx, batch) })
		}, func(LogResource) uint64 { return 0 }, store)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	defer q.Drain(ctx)
	resources := payloadFixture()
	if err := q.Write(ctx, resources); err != nil {
		t.Fatal(err)
	}
	if err := q.Flush(ctx); operationalerr.CodeOf(err) != operationalerr.CodeTimeout {
		t.Fatalf("Flush = %v, want timeout", err)
	}
	bodies := received()
	if len(bodies) != 1 || gate.Role() != ha.RoleLeader {
		t.Fatalf("POSTs=%d role=%s, want only the accepted prefix and still leader", len(bodies), gate.Role())
	}
	prefix := decodeResourceLogs(t, bodies[0])[0].GetScopeLogs()[0].GetLogRecords()
	if len(prefix) != 2 || prefix[0].GetEventName() != "example.event.0" || prefix[1].GetEventName() != "example.event.1" {
		t.Fatalf("first POST did not carry only the expected prefix: %v", prefix)
	}
	lane := store.SnapshotLanes()[0]
	if lane.State != pushstatus.LaneError || lane.LiveReady || !lane.Attempted || lane.LastSuccessMs == 0 || lane.LastErrorCode != operationalerr.CodeTimeout {
		t.Fatalf("readiness after failed Flush: %+v; want delivery error with the accepted prefix still recorded", lane)
	}
	st := store.Snapshot()[0]
	if st.Pushes != 1 || st.Failures != 0 || st.LastStatus != http.StatusOK || st.TotalItems != 2 ||
		st.LastAcknowledgement != (pushhook.Acknowledgement{Status: pushhook.AckAccepted, Unit: "log_records", Expected: 2, Accepted: 2}) {
		t.Fatalf("incomplete write changed the only request receipt: %+v", st)
	}
	loss := store.SnapshotQueues(nil)[0]
	if !loss.CurrentLoss || loss.DroppedItems != int64(len(resources)) || loss.LastErrorCode != operationalerr.CodeTimeout {
		t.Fatalf("queue should report loss in source envelopes, not records: %+v", loss)
	}
	if err := q.Write(ctx, resources[1:]); err != nil {
		t.Fatal(err)
	}
	if err := q.Flush(ctx); err != nil {
		t.Fatalf("next complete write failed: %v", err)
	}
	if lane := store.SnapshotLanes()[0]; !lane.LiveReady || lane.CurrentError || len(received()) != 2 {
		t.Fatalf("next successful push did not recover readiness: %+v POSTs=%d", lane, len(received()))
	}
}

type payloadGateProbe struct {
	*ha.Gate
	inspect func(context.Context, ha.Operation)
}

func (g payloadGateProbe) Do(ctx context.Context, op ha.Operation, fn func(context.Context) error) error {
	return g.Gate.Do(ctx, op, func(c context.Context) error {
		g.inspect(c, op)
		return fn(c)
	})
}

func TestLogsPayloadInheritsHADeadlineAndFence(t *testing.T) {
	for _, loseLeader := range []bool{false, true} {
		t.Run(fmt.Sprintf("loss=%t", loseLeader), func(t *testing.T) {
			s, received, observed := payloadReceiver(t, 640, nil)
			g := ha.NewGate()
			if err := g.Activate(t.Context(), func(context.Context) error { return nil }); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(g.Revoke)
			var deadline time.Time
			admitted := 0
			attempts := payloadGateProbe{g, func(ctx context.Context, op ha.Operation) {
				admitted++
				if end, ok := ctx.Deadline(); !ok || !end.Equal(deadline) || op != ha.Delivery {
					t.Errorf("attempt %d: deadline %v, operation %v, want enclosing %v and Delivery", admitted, end, op, deadline)
				}
			}}
			s.SetDelivery(httpretry.Delivery{Gate: attempts, HTTPTimeout: time.Second})
			observe := s.Observe
			s.Observe = func(ctx context.Context, ev pushhook.Event) {
				observe(ctx, ev)
				if loseLeader && ev.Acknowledgement.Status == pushhook.AckAccepted {
					// This follows a real response, not an encoder or sender entry.
					g.Revoke()
				}
			}
			b := ha.Bounded{Gate: g, Timeout: 2 * time.Second, Margin: 200 * time.Millisecond, Crash: func() { panic("delivery did not join") }}
			err := b.Run(t.Context(), ha.Delivery, func(ctx context.Context) error {
				deadline, _ = ctx.Deadline()
				return s.Write(ctx, payloadFixture())
			})
			if !loseLeader {
				if err != nil || admitted < 2 || admitted != len(received()) {
					t.Fatalf("unchanged authority should admit multiple parts: err=%v admissions=%d POSTs=%d", err, admitted, len(received()))
				}
				return
			}
			if !errors.Is(err, context.Canceled) && !errors.Is(err, ha.ErrNotLeader) {
				t.Fatalf("Write = %v, want terminal original authority loss", err)
			}
			if admitted != 1 || len(received()) != 1 || len(*observed) != 2 || (*observed)[0].Acknowledgement.Status != pushhook.AckAccepted {
				t.Fatalf("wanted one admitted POST and a status-only failure: admissions=%d POSTs=%d outcomes=%+v", admitted, len(received()), *observed)
			}
			failed := (*observed)[1]
			if !failed.IncompleteWrite || failed.Status != 0 || failed.Bytes != 0 || failed.Items != 0 || failed.ErrorCode == operationalerr.CodeNone {
				t.Fatalf("HA loss invented a suffix request or lost the error: %+v", failed)
			}
		})
	}
}
