// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/genai"
	"github.com/rknightion/synthkit/internal/semconv"
	"github.com/rknightion/synthkit/internal/sigil"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	sigilsink "github.com/rknightion/synthkit/internal/sink/sigil"
)

type FeedbackStatus struct {
	Available int  `json:"available"`
	Verified  bool `json:"verified"`
}

type readerTurn struct {
	conversation, trace, span string
	at                        time.Time
}

type readerTurns struct {
	mu      sync.Mutex
	pending []readerTurn
}

type readerObserver struct {
	dst   core.TraceWriter
	turns *readerTurns
}

// ObserveReaderTurns keeps only correlation IDs after a successful export.
// No feedback is sent on the telemetry path.
func (s *Service) ObserveReaderTurns(dst core.TraceWriter) core.TraceWriter {
	return readerObserver{dst, &s.readers}
}

var readerID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func (w readerObserver) Write(ctx context.Context, batch []otlp.Resource) error {
	if err := w.dst.Write(ctx, batch); err != nil {
		return err
	}
	for _, r := range batch {
		if r.Attrs["blueprint"] != "grot-matchdesk" || r.Attrs[semconv.AttrServiceName] != "grot-orchestrator" || r.Attrs[semconv.AttrServiceNamespace] != "grot" {
			continue
		}
		for _, sp := range r.Spans {
			id, _ := sp.Attrs[genai.AttrConversationID].(string)
			in, _ := sp.Attrs[genai.AttrInputMessages].(string)
			out, _ := sp.Attrs[genai.AttrOutputMessages].(string)
			if sp.Attrs[genai.AttrRecord] != "true" || sp.Attrs[genai.AttrAgentName] != "grot-orchestrator" ||
				sp.Attrs[genai.AttrOperationName] != genai.OpChat || in == "" || out == "" || !readerID.MatchString(id) || len(sp.TraceID) != 32 || len(sp.SpanID) != 16 {
				continue
			}
			w.turns.remember(readerTurn{id, sp.TraceID, sp.SpanID, time.Now()})
		}
	}
	return nil
}

func (r *readerTurns) remember(turn readerTurn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if slices.ContainsFunc(r.pending, func(t readerTurn) bool { return t.conversation == turn.conversation }) {
		return
	}
	const maxTurns = 32
	if len(r.pending) >= maxTurns {
		r.pending = slices.Delete(r.pending, 0, 1)
	}
	r.pending = append(r.pending, turn)
}

// Allow time for indexing. Consume both IDs before any network call so a
// partial or ambiguous submission is never retried by the next action.
func (r *readerTurns) pair(take bool) []readerTurn {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	r.pending = slices.DeleteFunc(r.pending, func(t readerTurn) bool { return now.Sub(t.at) > 15*time.Minute })
	var pair []readerTurn
	for _, t := range r.pending {
		if now.Sub(t.at) >= 15*time.Second {
			pair = append(pair, t)
		}
		if len(pair) == 2 {
			break
		}
	}
	if take && len(pair) == 2 {
		r.pending = slices.DeleteFunc(r.pending, func(t readerTurn) bool { return slices.Contains(pair, t) })
	}
	return pair
}

const readerPath = pluginPath + "/resources/query/conversations/"

func (s *Service) sendFeedback(ctx context.Context) error {
	pair := s.readers.pair(true)
	if len(pair) != 2 || s.ratings == nil {
		return errors.New("need two recent reader turns")
	}
	var inputs [2]sigil.ConversationRatingInput
	for i, t := range pair {
		id, err := s.guard.admin.readerGeneration(ctx, t)
		if err != nil || !s.guard.admin.checkReaderRating(ctx, t.conversation, nil) {
			return errors.New("reader feedback requires an unrated and verified turn")
		}
		rating := sigil.ConversationRatingValueGood
		if i == 1 {
			rating = sigil.ConversationRatingValueBad
		}
		inputs[i] = sigil.ConversationRatingInput{
			RatingID: "grot-reader-" + t.conversation, GenerationID: id, Rating: rating,
			RaterID: "grot-fictional-reader", Source: "synthkit-demo",
		}
	}
	for i, t := range pair {
		if err := s.ratings.WriteConversationRating(ctx, t.conversation, inputs[i]); err != nil ||
			!s.guard.admin.checkReaderRating(ctx, t.conversation, &inputs[i]) {
			return errors.New("reader feedback could not be verified")
		}
	}
	return nil
}

func (a *adminClient) readerGeneration(ctx context.Context, t readerTurn) (string, error) {
	type message struct {
		Role  string
		Parts []struct{ Text string }
	}
	var d struct {
		ID          string `json:"conversation_id"`
		Count       int    `json:"generation_count"`
		Generations []struct {
			ID            string `json:"generation_id"`
			Conversation  string `json:"conversation_id"`
			Trace         string `json:"trace_id"`
			Span          string `json:"span_id"`
			Agent         string `json:"agent_name"`
			Operation     string `json:"operation_name"`
			Input, Output []message
		}
	}
	invalid := errors.New("unverified match desk generation")
	if _, err := a.do(ctx, http.MethodGet, readerPath+t.conversation, nil, &d); err != nil || d.ID != t.conversation || (d.Count != 5 && d.Count != 6) || len(d.Generations) != d.Count {
		return "", invalid
	}
	text := func(m []message, role string) bool {
		return len(m) == 1 && m[0].Role == role && len(m[0].Parts) == 1 && m[0].Parts[0].Text != ""
	}
	var found string
	for _, g := range d.Generations {
		if g.Agent != "grot-orchestrator" {
			continue
		}
		if found != "" || g.Conversation != d.ID || g.ID == "" || g.Trace != t.trace || g.Span != t.span ||
			g.Operation != genai.OpChat || !text(g.Input, "MESSAGE_ROLE_USER") || !text(g.Output, "MESSAGE_ROLE_ASSISTANT") {
			return "", invalid
		}
		found = g.ID
	}
	if found == "" {
		return "", invalid
	}
	return found, nil
}

func (a *adminClient) checkReaderRating(ctx context.Context, id string, want *sigil.ConversationRatingInput) bool {
	var page struct {
		Items []sigilsink.ConversationRating `json:"items"`
		Next  *string                        `json:"next_cursor"`
	}
	if _, err := a.do(ctx, http.MethodGet, readerPath+id+"/ratings?limit=10", nil, &page); err != nil || page.Next == nil || *page.Next != "" || page.Items == nil {
		return false
	}
	if want == nil {
		return len(page.Items) == 0
	}
	if len(page.Items) != 1 {
		return false
	}
	got := page.Items[0]
	return got.ConversationID == id && got.RatingID == want.RatingID && got.GenerationID == want.GenerationID &&
		got.Comment == "" && len(got.Metadata) == 0 && got.Rating == string(want.Rating) && got.Source == want.Source && got.RaterID == want.RaterID
}
