// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	turnOne        = "11111111-1111-4111-8111-111111111111"
	turnTwo        = "22222222-2222-4222-8222-222222222222"
	collectionUUID = "33333333-3333-4333-8333-333333333333"
	questionText   = `"Did the match desk answer the reader's question clearly?"`
	answerType     = `{"key":"answers_reader","type":"bool","pass_value":true}`
	questionJSON   = `{"evaluator_id":"grot_desk_review","version":"1","kind":"human","description":` + questionText + `,"config":{},"output_keys":[` + answerType + `]}`
	collectionJSON = `{"name":"Grot match desk review","description":"Two synthetic Grot reader conversations for human review."}`
	savedOne       = `{"saved_id":"grot-review-` + turnOne + `","conversation_id":"` + turnOne + `","name":"Grot reader 1"}`
	savedTwo       = `{"saved_id":"grot-review-` + turnTwo + `","conversation_id":"` + turnTwo + `","name":"Grot reader 2"}`
	queueJSON      = `{"collection_id":"` + collectionUUID + `","rubric_evaluator_ids":["grot_desk_review"]}`
	pendingQueue   = `{"collection_id":"` + collectionUUID + `","name":"Grot match desk review","total":2,"reviewed":0,"pending":2,
		"rubric":[{"evaluator_id":"grot_desk_review","evaluator_version":"1","description":` + questionText + `,"output_key":` + answerType + `}],
		"items":[{"conversation_id":"` + turnTwo + `","reviewed":false,"scores":[]},{"conversation_id":"` + turnOne + `","reviewed":false,"scores":[]}]}`
)

type reviewCall struct {
	path, body, reply string
}

func reviewTurns() []readerTurn {
	at := time.Now().Add(-time.Minute)
	return []readerTurn{
		{turnOne, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "aaaaaaaaaaaaaaaa", at},
		{turnTwo, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "bbbbbbbbbbbbbbbb", at},
	}
}

// Exercise the whole admin HTTP exchange. Every mutation has an independent
// GET receipt and the fixture allows no submits, patches, deletes or retries.
func reviewService(t *testing.T, calls []reviewCall) *Service {
	t.Helper()
	var count atomic.Int32
	t.Cleanup(func() {
		if got := int(count.Load()); got != len(calls) {
			t.Errorf("got %d requests, want %d", got, len(calls))
		}
	})
	admin := testEvaluationAdmin(t, func(w http.ResponseWriter, r *http.Request) {
		i := int(count.Add(1)) - 1
		if i >= len(calls) {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		call := calls[i]
		method := http.MethodGet
		if call.body != "" {
			method = http.MethodPost
			var want, got map[string]any
			if json.Unmarshal([]byte(call.body), &want) != nil || json.NewDecoder(r.Body).Decode(&got) != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("unexpected body at %s: %v", call.path, got)
			}
		}
		if method != r.Method || call.path != r.URL.RequestURI() {
			t.Errorf("got %s %s, want %s %s", r.Method, r.URL, method, call.path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if call.reply == "" {
			http.Error(w, "private details", http.StatusBadGateway)
			return
		}
		fmt.Fprint(w, call.reply)
	})
	s := &Service{guard: &Guard{admin: admin, tenant: "123"}}
	s.readers.pending = reviewTurns()
	return s
}

func reviewFixture() (create, refresh []reviewCall) {
	turns := reviewTurns()
	const conversations = "/api/plugins/grafana-agento11y-app/resources/query/conversations/"
	const collection = evaluationAPI + "collections/" + collectionUUID
	const memberPath = collection + "/members"
	const queuePath = evaluationAPI + "review-queues/" + collectionUUID
	question := `{"tenant_id":"123","is_predefined":false,` + questionJSON[1:]
	empty := `{"tenant_id":"123","collection_id":"` + collectionUUID + `","member_count":0,` + collectionJSON[1:]
	full := strings.Replace(empty, `"member_count":0`, `"member_count":2`, 1)
	one := `{"tenant_id":"123","source":"telemetry",` + savedOne[1:]
	two := `{"tenant_id":"123","source":"telemetry",` + savedTwo[1:]
	members := evaluationList(two + "," + one)
	configs := `{"items":[{"tenant_id":"123",` + queueJSON[1:] + `]}`
	create = []reviewCall{
		{conversations + turnOne, "", feedbackConversation(turns[0], "generation-one")},
		{conversations + turnTwo, "", feedbackConversation(turns[1], "generation-two")},
		{evaluationAPI + "collections?limit=500", "", evaluationList("")},
		{evaluationAPI + "evaluators?limit=500", "", evaluationList(storedEvaluator)},
		{evaluationAPI + "review-queues?view=configs", "", `{"items":[]}`},
		{evaluationAPI + "saved-conversations?limit=500", "", evaluationList("")},
		{evaluationAPI + "evaluators", questionJSON, question},
		{evaluationAPI + "evaluators/grot_desk_review", "", question},
		{evaluationAPI + "collections", collectionJSON, empty},
		{collection, "", empty},
		{evaluationAPI + "saved-conversations", savedOne, one},
		{evaluationAPI + "saved-conversations/grot-review-" + turnOne, "", one},
		{evaluationAPI + "saved-conversations", savedTwo, two},
		{evaluationAPI + "saved-conversations/grot-review-" + turnTwo, "", two},
		{memberPath, `{"saved_ids":["grot-review-` + turnOne + `","grot-review-` + turnTwo + `"]}`, `{"status":"ok"}`},
		{memberPath + "?limit=500", "", members},
		{evaluationAPI + "review-queues", queueJSON, pendingQueue},
		{queuePath, "", pendingQueue},
	}
	refresh = []reviewCall{
		{evaluationAPI + "collections?limit=500", "", evaluationList(full)},
		{evaluationAPI + "evaluators?limit=500", "", evaluationList(storedEvaluator + "," + question)},
		{evaluationAPI + "review-queues?view=configs", "", configs},
		{memberPath + "?limit=500", "", members},
		{queuePath, "", pendingQueue},
	}
	return create, refresh
}

func TestPrepareReview(t *testing.T) {
	create, refresh := reviewFixture()
	s := reviewService(t, append(create, refresh...))
	if err := s.prepareReview(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(s.readers.pair(false)) != 2 {
		t.Error("review preparation consumed turns needed for optional reader feedback")
	}
	s.readers.pending = nil
	if got := s.reviewState(t.Context()); got != "ready" {
		t.Errorf("refresh after restart = %q", got)
	}
}

func TestPrepareReviewStopsAtFailedRequest(t *testing.T) {
	create, _ := reviewFixture()
	for i, call := range create {
		t.Run(fmt.Sprintf("step-%d/%s", i, strings.TrimPrefix(call.path, evaluationAPI)), func(t *testing.T) {
			calls := append([]reviewCall(nil), create[:i+1]...)
			calls[i].reply = ""
			if err := reviewService(t, calls).prepareReview(t.Context()); err == nil || strings.Contains(err.Error(), "private") {
				t.Errorf("unsafe error %v", err)
			}
		})
	}
}

func TestPrepareReviewRefusesDrift(t *testing.T) {
	create, refresh := reviewFixture()
	for _, tc := range []struct {
		name  string
		step  int
		reply string
	}{
		{"no recent pair", -1, ""},
		{"wrong second trace", 1, strings.ReplaceAll(create[1].reply, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")},
		{"collection name taken", 2, evaluationList(create[8].reply)},
		{"incomplete inventory", 2, `{"items":[],"next_cursor":"more"}`},
		{"question ID taken", 3, refresh[1].reply},
		{"foreign tenant", 3, strings.Replace(create[3].reply, "123", "999", 1)},
		{"question linked elsewhere", 4, refresh[2].reply},
		{"already saved", 5, evaluationList(strings.Replace(create[13].reply, "grot-review-", "another-", 1))},
		{"changed evaluator", 7, strings.Replace(create[7].reply, "human", "regex", 1)},
		{"invalid collection path", 8, strings.Replace(create[8].reply, collectionUUID, "../other", 1)},
		{"wrong collection tenant", 8, strings.Replace(create[8].reply, "123", "999", 1)},
		{"collection already populated", 9, strings.Replace(create[9].reply, `"member_count":0`, `"member_count":1`, 1)},
		{"manual bookmark", 11, strings.Replace(create[11].reply, "telemetry", "manual", 1)},
		{"wrong second bookmark", 13, create[11].reply},
		{"duplicate members", 15, evaluationList(create[11].reply + "," + create[11].reply)},
		{"partial membership", 15, strings.Replace(create[15].reply, `"next_cursor":""`, `"next_cursor":"more"`, 1)},
		{"wrong question", 17, strings.Replace(pendingQueue, "answers_reader", "other", 1)},
		{"repeated conversation", 17, strings.Replace(pendingQueue, turnOne, turnTwo, 1)},
		{"already reviewed", 17, partlyReviewed()},
		{"wrong pending count", 17, strings.Replace(pendingQueue, `"pending":2`, `"pending":1`, 1)},
		{"truncated queue", 17, `{"truncated":true,` + pendingQueue[1:]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := append([]reviewCall(nil), create[:tc.step+1]...)
			if tc.step >= 0 {
				calls[tc.step].reply = tc.reply
			}
			s := reviewService(t, calls)
			if tc.step < 0 {
				s.readers.pending[1].at = time.Now()
			}
			if err := s.prepareReview(t.Context()); err == nil {
				t.Error("prepared an unverified queue")
			}
		})
	}
}

func partlyReviewed() string {
	q := strings.Replace(pendingQueue, `"reviewed":0,"pending":2`, `"reviewed":1,"pending":1`, 1)
	return strings.Replace(q, `"reviewed":false,"scores":[]`, `"reviewed":true,"scores":[{"reviewer":"private"}]`, 1)
}

func TestReviewState(t *testing.T) {
	create, refresh := reviewFixture()
	for _, tc := range []struct {
		name, want string
		calls      []reviewCall
	}{
		{"empty", "missing", create[2:5]},
		{"missing queue", "conflict", []reviewCall{refresh[0], refresh[1], create[4]}},
		{"missing question", "conflict", []reviewCall{refresh[0], create[3], refresh[2]}},
		{"unavailable", "unavailable", []reviewCall{{refresh[0].path, "", `{}`}}},
		{"queue read denied", "unavailable", append(refresh[:4:4], reviewCall{refresh[4].path, "", ""})},
		{"partial setup", "conflict", []reviewCall{{refresh[0].path, "", evaluationList(create[8].reply)}}},
		{"duplicate name", "conflict", []reviewCall{{refresh[0].path, "", strings.Replace(refresh[0].reply, `"items":[`, `"items":[`+strings.Replace(create[8].reply, `"member_count":0`, `"member_count":2`, 1)+",", 1)}}},
		{"review in progress", "ready", append(refresh[:4:4], reviewCall{refresh[4].path, "", partlyReviewed()})},
		{"changed answers", "conflict", append(refresh[:4:4], reviewCall{refresh[4].path, "", strings.Replace(pendingQueue, `"pass_value":true`, `"pass_value":false`, 1)})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := reviewService(t, tc.calls).reviewState(t.Context()); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
