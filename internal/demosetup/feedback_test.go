// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sigil"
)

type feedbackWriter func(string, sigil.ConversationRatingInput) error

func (f feedbackWriter) WriteConversationRating(_ context.Context, id string, in sigil.ConversationRatingInput) error {
	return f(id, in)
}

func feedbackGeneration(turn readerTurn, generation string) string {
	return fmt.Sprintf(`{"conversation_id":"%[1]s","generation_id":"%[2]s","agent_name":"grot-orchestrator","operation_name":"chat",
		"trace_id":"%[3]s","span_id":"%[4]s",
		"input":[{"role":"MESSAGE_ROLE_USER","parts":[{"text":"private-question"}]}],
		"output":[{"role":"MESSAGE_ROLE_ASSISTANT","parts":[{"text":"private-answer"}]}]}`,
		turn.conversation, generation, turn.trace, turn.span)
}

func feedbackConversation(turn readerTurn, generation string) string {
	return fmt.Sprintf(`{"conversation_id":"%s","generation_count":5,"generations":[
		{"agent_name":"grot-odds"},{"agent_name":"grot-compliance"},%s,
		{"agent_name":"grot-news"},{"agent_name":"grot-editorial"}]}`, turn.conversation, feedbackGeneration(turn, generation))
}

func TestSendFeedback(t *testing.T) {
	at := time.Now().Add(-time.Minute)
	turns := [2]readerTurn{
		{conversation: "11111111-1111-4111-8111-111111111111", trace: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", span: "aaaaaaaaaaaaaaaa", at: at},
		{conversation: "22222222-2222-4222-8222-222222222222", trace: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", span: "bbbbbbbbbbbbbbbb", at: at},
	}
	generations := [2]string{"33333333-3333-4333-8333-333333333333", "44444444-4444-4444-8444-444444444444"}
	second := feedbackConversation(turns[1], generations[1])
	for _, tc := range []struct {
		name       string
		secondBody string
		wantWrites int
	}{
		{"verified pair", second, 2},
		{"other trace", strings.Replace(second, turns[1].trace, turns[0].trace, 1), 0},
		{"other span", strings.Replace(second, `"span_id":"`+turns[1].span, `"span_id":"`+turns[0].span, 1), 0},
		{"other agent", strings.Replace(second, "grot-orchestrator", "another-agent", 1), 0},
		{"duplicate orchestrator", strings.Replace(second, `{"agent_name":"grot-news"}`, feedbackGeneration(turns[1], generations[1]), 1), 0},
		{"no answer", strings.Replace(second, "private-answer", "", 1), 0},
		{"already rated", second, 0},
		{"write failed", second, 1},
		{"wrong readback", second, 1},
		{"wrong second readback", second, 2},
		{"unexpected comment", second, 1},
		{"unexpected metadata", second, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var loaded, unrated, readBack [2]bool
			var posted [2]sigil.ConversationRatingInput
			conversations := [2]string{feedbackConversation(turns[0], generations[0]), tc.secondBody}
			if !json.Valid([]byte(tc.secondBody)) {
				t.Fatal("broken conversation fixture")
			}
			writes := 0
			retry := false
			admin := testEvaluationAdmin(t, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if retry {
					t.Error("retried a previously consumed pair")
				}
				for i, turn := range turns {
					base := "/api/plugins/grafana-agento11y-app/resources/query/conversations/" + turn.conversation
					switch r.Method + " " + r.URL.RequestURI() {
					case "GET " + base:
						loaded[i] = true
						fmt.Fprint(w, conversations[i])
						return
					case "GET " + base + "/ratings?limit=10":
						if posted[i].RatingID == "" {
							unrated[i] = true
							if i == 1 && tc.name == "already rated" {
								fmt.Fprint(w, evaluationList(`{"rating_id":"prior","conversation_id":"`+turn.conversation+`","rating":"CONVERSATION_RATING_VALUE_GOOD","comment":"private-comment"}`))
								return
							}
							fmt.Fprint(w, evaluationList(""))
							return
						}
						readBack[i] = true
						stored := posted[i]
						switch tc.name {
						case "wrong readback":
							stored.GenerationID = generations[1-i]
						case "wrong second readback":
							if writes == 2 {
								stored.RatingID = "different-id"
							}
						case "unexpected comment":
							stored.Comment = "private-comment"
						case "unexpected metadata":
							stored.Metadata = map[string]any{"extra": "private-metadata"}
						}
						data, _ := json.Marshal(struct {
							Conversation string `json:"conversation_id"`
							sigil.ConversationRatingInput
						}{turn.conversation, stored})
						fmt.Fprint(w, evaluationList(string(data)))
						return
					}
				}
				t.Errorf("unexpected request %s %s", r.Method, r.URL)
				w.WriteHeader(http.StatusBadRequest)
			})
			writer := feedbackWriter(func(id string, in sigil.ConversationRatingInput) error {
				mu.Lock()
				defer mu.Unlock()
				writes++
				if !loaded[0] || !loaded[1] || !unrated[0] || !unrated[1] {
					t.Error("rated before checking both conversations")
				}
				if writes == 2 && !readBack[0] && !readBack[1] {
					t.Error("second write before verifying first rating")
				}
				for i, turn := range turns {
					if id != turn.conversation {
						continue
					}
					data, err := json.Marshal(in)
					if err != nil || strings.Contains(string(data), "private-") || in.Comment != "" || len(in.Metadata) != 0 {
						t.Error("unsafe rating body")
					}
					if in.Source != "synthkit-demo" || in.RaterID != "grot-fictional-reader" {
						t.Error("missing fictional demo attribution")
					}
					if in.RatingID == "" || posted[i].RatingID != "" || in.GenerationID != generations[i] {
						t.Error("missing, duplicate or misdirected rating")
					}
					posted[i] = in
					if tc.name == "write failed" {
						return errors.New("private-writer-error")
					}
					return nil
				}
				t.Error("unexpected conversation")
				return errors.New("unexpected conversation")
			})
			s := &Service{guard: &Guard{admin: admin}, ratings: writer}
			s.readers.pending = []readerTurn{turns[0], turns[1]}
			err := s.sendFeedback(t.Context())
			if (err == nil) != (tc.name == "verified pair") || (err != nil && strings.Contains(err.Error(), "private-")) {
				t.Errorf("unexpected result %v", err)
			}
			mu.Lock()
			retry = true
			mu.Unlock()
			if s.sendFeedback(t.Context()) == nil {
				t.Error("reused consumed turns")
			}
			mu.Lock()
			defer mu.Unlock()
			if writes != tc.wantWrites {
				t.Fatalf("got %d rating writes, want %d", writes, tc.wantWrites)
			}
			if tc.wantWrites == 2 {
				values := map[sigil.ConversationRatingValue]bool{posted[0].Rating: true, posted[1].Rating: true}
				if !readBack[0] || !readBack[1] || !values[sigil.ConversationRatingValueGood] || !values[sigil.ConversationRatingValueBad] || posted[0].RatingID == posted[1].RatingID {
					t.Error("expected two verified ratings with distinct IDs, one good and one bad")
				}
			}
		})
	}
}
