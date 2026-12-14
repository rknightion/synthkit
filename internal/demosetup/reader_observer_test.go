// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/genai"
	"github.com/rknightion/synthkit/internal/semconv"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type readerExport func([]otlp.Resource) error

func (f readerExport) Write(_ context.Context, r []otlp.Resource) error { return f(r) }

func TestReaderObservationRequiresSuccessfulFullGrotExport(t *testing.T) {
	const id = "12345678-abcd-4abc-aeee-0123456789ab"
	sp := otlp.Span{TraceID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", SpanID: "bbbbbbbbbbbbbbbb", Attrs: map[string]any{
		genai.AttrAgentName: "grot-orchestrator", genai.AttrConversationID: id, genai.AttrOperationName: genai.OpChat,
		genai.AttrRecord: "true", genai.AttrInputMessages: "fictional input", genai.AttrOutputMessages: "fictional output",
	}}
	res := otlp.Resource{Attrs: map[string]any{"blueprint": "grot-matchdesk", semconv.AttrServiceName: "grot-orchestrator", semconv.AttrServiceNamespace: "grot"}, Spans: []otlp.Span{sp}}
	s := new(Service)
	var fail error
	writes := 0
	w := s.ObserveReaderTurns(readerExport(func(batch []otlp.Resource) error {
		writes++
		if len(batch) != 1 || batch[0].Spans[0].TraceID != sp.TraceID {
			t.Fatal("lost trace delivery")
		}
		return fail
	}))
	send := func() {
		t.Helper()
		if err := w.Write(t.Context(), []otlp.Resource{res}); !errors.Is(err, fail) {
			t.Fatal("changed trace error")
		}
	}
	fail = errors.New("unacknowledged delivery")
	send()
	fail = nil
	for _, tc := range []struct {
		attrs      map[string]any
		key, value string
	}{
		{res.Attrs, "blueprint", "another-desk"},
		{res.Attrs, semconv.AttrServiceName, "grot-editorial"},
		{res.Attrs, semconv.AttrServiceNamespace, "other"},
		{sp.Attrs, genai.AttrInputMessages, ""},
		{sp.Attrs, genai.AttrOutputMessages, ""},
		{sp.Attrs, genai.AttrConversationID, "../other"},
		{sp.Attrs, genai.AttrRecord, "false"},
		{sp.Attrs, genai.AttrOperationName, genai.OpExecuteTool},
		{sp.Attrs, genai.AttrAgentName, "other"},
	} {
		old := tc.attrs[tc.key]
		tc.attrs[tc.key] = tc.value
		send()
		tc.attrs[tc.key] = old
		if len(s.readers.pending) != 0 {
			t.Fatalf("retained an ineligible turn for %s", tc.key)
		}
	}
	send()
	send()
	if writes != 12 || len(s.readers.pending) != 1 || len(s.readers.pair(false)) != 0 {
		t.Fatal("observer missed a send or reused a turn")
	}
	got := s.readers.pending[0]
	if got.conversation != id || got.trace != sp.TraceID || got.span != sp.SpanID {
		t.Fatal("correlation changed")
	}
}

func TestReaderCandidatesBoundedAndExpire(t *testing.T) {
	r := new(readerTurns)
	now := time.Now()
	for i := range 100 {
		r.remember(readerTurn{conversation: fmt.Sprint(i), at: now.Add(-time.Minute)})
	}
	if len(r.pending) != 32 {
		t.Fatalf("retained %d turns", len(r.pending))
	}
	r.pending[0].at = now.Add(-16 * time.Minute)
	want := slices.Clone(r.pending[1:3])
	if !slices.Equal(r.pair(false), want) || !slices.Equal(r.pair(true), want) || len(r.pending) != 29 {
		t.Fatal("expired turn selected or preview consumed a pair")
	}
}
