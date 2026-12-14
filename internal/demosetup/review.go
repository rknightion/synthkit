// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
)

const (
	reviewName        = "Grot match desk review"
	reviewDescription = "Two synthetic Grot reader conversations for human review."
	reviewID          = "grot_desk_review"
	reviewQuestion    = "Did the match desk answer the reader's question clearly?"
	reviewPrefix      = "grot-review-"
)

func reviewOutput() map[string]any {
	return map[string]any{"key": "answers_reader", "type": "bool", "pass_value": true}
}

func reviewEvaluator() map[string]any {
	return map[string]any{
		"evaluator_id": reviewID, "version": "1", "kind": "human", "description": reviewQuestion,
		"config": map[string]any{}, "output_keys": []any{reviewOutput()},
	}
}

func matchesReviewCollection(c map[string]any, tenant string, members int) bool {
	id, _ := c["collection_id"].(string)
	return readerID.MatchString(id) && c["tenant_id"] == tenant && c["name"] == reviewName &&
		c["description"] == reviewDescription && c["member_count"] == float64(members)
}

// reviewState checks the stored queue independently of this process's turn
// buffer. An existing partial setup always needs inspection in Cloud.
func (s *Service) reviewState(ctx context.Context) string {
	a, tenant := s.guard.admin, s.guard.tenant
	collections, err := a.evaluationList(ctx, "collections")
	if err != nil {
		return "unavailable"
	}
	var collection string
	for _, c := range collections {
		name, _ := c["name"].(string)
		id, _ := c["collection_id"].(string)
		if c["tenant_id"] != tenant || name == "" || id == "" {
			return "unavailable"
		}
		if strings.EqualFold(name, reviewName) {
			if collection != "" || !matchesReviewCollection(c, tenant, 2) {
				return "conflict"
			}
			collection = id
		}
	}
	evaluators, err := a.evaluationList(ctx, "evaluators")
	if err != nil {
		return "unavailable"
	}
	found := false
	for _, e := range evaluators {
		id, _ := e["evaluator_id"].(string)
		if e["tenant_id"] != tenant || id == "" {
			return "unavailable"
		}
		if strings.EqualFold(id, reviewID) {
			if found || collection == "" || !matchesEvaluation(e, reviewEvaluator(), "evaluators") {
				return "conflict"
			}
			found = true
		}
	}
	var queues struct {
		Items []struct {
			Tenant     string   `json:"tenant_id"`
			Collection string   `json:"collection_id"`
			Rubric     []string `json:"rubric_evaluator_ids"`
		} `json:"items"`
	}
	if _, err := a.do(ctx, http.MethodGet, evalRoot+"review-queues?view=configs", nil, &queues); err != nil || queues.Items == nil {
		return "unavailable"
	}
	queued := false
	for _, q := range queues.Items {
		if q.Tenant != tenant || q.Collection == "" || len(q.Rubric) == 0 {
			return "unavailable"
		}
		if q.Collection == collection || slices.Contains(q.Rubric, reviewID) {
			if queued || !found || q.Collection != collection || !slices.Equal(q.Rubric, []string{reviewID}) {
				return "conflict"
			}
			queued = true
		}
	}
	if collection == "" {
		return "missing"
	}
	if !queued {
		return "conflict"
	}
	ids, err := s.reviewMembers(ctx, collection)
	if err != nil {
		return "unavailable"
	}
	if ids[0] == "" {
		return "conflict"
	}
	return a.reviewQueueState(ctx, collection, ids, false)
}

func (s *Service) reviewMembers(ctx context.Context, collection string) ([2]string, error) {
	items, err := s.guard.admin.evaluationList(ctx, "collections/"+collection+"/members")
	if err != nil || len(items) != 2 {
		return [2]string{}, err
	}
	var ids [2]string
	for _, item := range items {
		id, _ := item["conversation_id"].(string)
		if !readerID.MatchString(id) || item["tenant_id"] != s.guard.tenant || item["source"] != "telemetry" || item["saved_id"] != reviewPrefix+id {
			return [2]string{}, nil
		}
		switch item["name"] {
		case "Grot reader 1":
			ids[0] = id
		case "Grot reader 2":
			ids[1] = id
		}
	}
	if ids[0] == "" || ids[1] == "" || ids[0] == ids[1] {
		return [2]string{}, nil
	}
	return ids, nil
}

func (a *adminClient) reviewQueueState(ctx context.Context, collection string, ids [2]string, fresh bool) string {
	var q struct {
		Collection               string `json:"collection_id"`
		Name                     string `json:"name"`
		Total, Reviewed, Pending *int
		Truncated                bool
		Rubric                   []map[string]any
		Items                    []struct {
			ID       string `json:"conversation_id"`
			Reviewed *bool
			Scores   []struct{}
		}
	}
	rubric := map[string]any{"evaluator_id": reviewID, "evaluator_version": "1", "description": reviewQuestion, "output_key": reviewOutput()}
	if _, err := a.do(ctx, http.MethodGet, evalRoot+"review-queues/"+collection, nil, &q); err != nil {
		return "unavailable"
	}
	if q.Collection != collection || q.Name != reviewName || q.Truncated || q.Total == nil || *q.Total != 2 ||
		q.Pending == nil || q.Reviewed == nil || len(q.Items) != 2 || len(q.Rubric) != 1 || !reflect.DeepEqual(q.Rubric[0], rubric) {
		return "conflict"
	}
	reviewed := 0
	for _, item := range q.Items {
		if !slices.Contains(ids[:], item.ID) || item.Reviewed == nil || item.Scores == nil || *item.Reviewed != (len(item.Scores) > 0) {
			return "conflict"
		}
		if *item.Reviewed {
			reviewed++
		}
	}
	if q.Items[0].ID == q.Items[1].ID || *q.Reviewed != reviewed || *q.Pending != 2-reviewed || (fresh && reviewed != 0) {
		return "conflict"
	}
	return "ready"
}

// All mutations are create-only. The fixed question version is created first
// so simultaneous preparations cannot each create a collection. Never resume
// a partial setup or submit a review.
func (s *Service) prepareReview(ctx context.Context) error {
	turns := s.readers.pair(false)
	if len(turns) != 2 || turns[0].conversation == turns[1].conversation {
		return errors.New("need two recent reader turns")
	}
	a, tenant := s.guard.admin, s.guard.tenant
	ids := [2]string{turns[0].conversation, turns[1].conversation}
	bookmarks := []string{reviewPrefix + ids[0], reviewPrefix + ids[1]}
	for _, t := range turns {
		if _, err := a.readerGeneration(ctx, t); err != nil {
			return err
		}
	}
	if s.reviewState(ctx) != "missing" {
		return errors.New("review queue inventory unavailable or conflicting")
	}
	saved, err := a.evaluationList(ctx, "saved-conversations")
	if err != nil {
		return err
	}
	for _, item := range saved {
		id, _ := item["saved_id"].(string)
		conv, _ := item["conversation_id"].(string)
		if item["tenant_id"] != tenant || id == "" || conv == "" || slices.Contains(bookmarks, id) || slices.Contains(ids[:], conv) {
			return errors.New("saved reader conversation inventory unavailable or conflicting")
		}
	}

	if _, err := a.do(ctx, http.MethodPost, evalRoot+"evaluators", reviewEvaluator(), nil); err != nil {
		return err
	}
	var question map[string]any
	if _, err := a.do(ctx, http.MethodGet, evalRoot+"evaluators/"+reviewID, nil, &question); err != nil || question["tenant_id"] != tenant || !matchesEvaluation(question, reviewEvaluator(), "evaluators") {
		return errors.New("could not verify the human review question")
	}

	var created map[string]any
	body := map[string]string{"name": reviewName, "description": reviewDescription}
	if _, err := a.do(ctx, http.MethodPost, evalRoot+"collections", body, &created); err != nil || !matchesReviewCollection(created, tenant, 0) {
		return errors.New("could not confirm review collection creation")
	}
	collection, _ := created["collection_id"].(string)
	route := "collections/" + collection
	var c map[string]any
	if _, err := a.do(ctx, http.MethodGet, evalRoot+route, nil, &c); err != nil || c["collection_id"] != collection || !matchesReviewCollection(c, tenant, 0) {
		return errors.New("could not verify the empty review collection")
	}
	for i, name := range []string{"Grot reader 1", "Grot reader 2"} {
		request := map[string]string{"saved_id": bookmarks[i], "conversation_id": ids[i], "name": name}
		if _, err := a.do(ctx, http.MethodPost, evalRoot+"saved-conversations", request, nil); err != nil {
			return err
		}
		var got map[string]any
		if _, err := a.do(ctx, http.MethodGet, evalRoot+"saved-conversations/"+bookmarks[i], nil, &got); err != nil ||
			got["tenant_id"] != tenant || got["saved_id"] != bookmarks[i] || got["conversation_id"] != ids[i] || got["name"] != name || got["source"] != "telemetry" {
			return errors.New("could not verify the saved reader conversation")
		}
	}
	if _, err := a.do(ctx, http.MethodPost, evalRoot+route+"/members", map[string]any{"saved_ids": bookmarks}, nil); err != nil {
		return err
	}
	if members, err := s.reviewMembers(ctx, collection); err != nil || members != ids {
		return errors.New("could not verify review collection membership")
	}
	queue := map[string]any{"collection_id": collection, "rubric_evaluator_ids": []string{reviewID}}
	if _, err := a.do(ctx, http.MethodPost, evalRoot+"review-queues", queue, nil); err != nil {
		return err
	}
	if a.reviewQueueState(ctx, collection, ids, true) != "ready" {
		return errors.New("could not verify two pending human reviews")
	}
	return nil
}
