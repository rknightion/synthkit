// SPDX-License-Identifier: AGPL-3.0-only

package sigil

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/rknightion/synthkit/internal/operationalerr"
	"github.com/rknightion/synthkit/internal/pushhook"
	nativesigil "github.com/rknightion/synthkit/internal/sigil"
	"github.com/rknightion/synthkit/internal/sink/httpretry"
	sigilv1 "github.com/rknightion/synthkit/internal/sink/sigil/v1"
)

// Sink POSTs sigil ingest batches to the three native ingest endpoints via
// HTTP+protojson + HTTP Basic auth. No gRPC; no OTel SDK.
type Sink struct {
	endpoint string
	auth     string // "Basic <base64(tenantID:token)>"
	tenantID string
	hc       *http.Client
	delivery httpretry.Delivery
	policy   httpretry.Policy
	dryRun   bool

	// Observe receives one sanitized terminal aggregate per admitted non-empty Write.
	// Already-canceled calls and empty writes are silent. Items counts confirmed
	// logical items, independently of queue-envelope loss.
	Observe pushhook.Observer

	invGenerations   atomic.Int64
	invWorkflowSteps atomic.Int64
	invScores        atomic.Int64

	// invOpMu guards invOpNames; only written in dry-run.
	invOpMu    sync.Mutex
	invOpNames map[string]bool // distinct generation operation_name values
}

var jsonMarshal = protojson.MarshalOptions{UseProtoNames: true}

const maxResponseBodyBytes = 1 << 20

// New creates a sigil Sink that POSTs to endpoint, authenticating with
// HTTP Basic auth using tenantID:token. dryRun=true short-circuits the POST
// and bumps Inventory counters instead.
func New(endpoint, tenantID, token string, dryRun bool) (*Sink, error) {
	// In DRY_RUN the sink never POSTs, so empty creds are fine (mirrors promrw/otlp): this lets
	// `-once -dump` surface the sigil inventory with no GC_SIGIL_* configured. Live mode requires it.
	if endpoint == "" && !dryRun {
		return nil, fmt.Errorf("sigil: endpoint must not be empty")
	}
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte(tenantID+":"+token))
	return &Sink{
		endpoint:   endpoint,
		auth:       auth,
		tenantID:   tenantID,
		hc:         httpretry.NewSinkClient(15*time.Second, 1),
		delivery:   httpretry.DefaultDelivery(),
		policy:     httpretry.EmitOncePolicy(),
		dryRun:     dryRun,
		invOpNames: map[string]bool{},
	}, nil
}

// SetDelivery installs the sender count and delivery policy before use.
func (s *Sink) SetDelivery(d httpretry.Delivery) {
	s.delivery = d
	d.ConfigureSinkClient(s.hc, 1)
}

// Write implements core.SigilWriter. For each Export it POSTs non-empty
// generation/workflow-step/score slices to the three ingest endpoints.
// In DRY_RUN mode it skips the POST and increments Inventory instead.
func (s *Sink) Write(ctx context.Context, batches []nativesigil.Export) (terminalErr error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Admission precedes conversion. Keep the caller's absolute whole-write
	// deadline across every stage, rather than restarting it per endpoint.
	start := time.Now()
	var (
		allGens   []*sigilv1.Generation
		allSteps  []*sigilv1.WorkflowStep
		allScores []*sigilv1.ScoreItem
	)

	for _, b := range batches {
		if err := validateScores(b.Scores); err != nil {
			return err
		}
		if err := validatePartKinds(b.Generations); err != nil {
			return err
		}
		allGens = append(allGens, toProtoGenerations(b.Generations)...)
		allSteps = append(allSteps, toProtoWorkflowSteps(b.WorkflowSteps)...)
		allScores = append(allScores, toProtoScores(b.Scores)...)
	}
	items := len(allGens) + len(allSteps) + len(allScores)
	if items == 0 {
		return nil
	}

	status, delivered := 0, 0
	defer func() {
		s.observe(ctx, delivered, status, time.Since(start), s.dryRun, terminalErr)
	}()

	if s.dryRun {
		s.invGenerations.Add(int64(len(allGens)))
		s.invWorkflowSteps.Add(int64(len(allSteps)))
		s.invScores.Add(int64(len(allScores)))
		if len(allGens) > 0 {
			s.invOpMu.Lock()
			for _, g := range allGens {
				if op := g.GetOperationName(); op != "" {
					s.invOpNames[op] = true
				}
			}
			s.invOpMu.Unlock()
		}
		delivered = items
		return nil
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	if len(allGens) > 0 {
		req := &sigilv1.ExportGenerationsRequest{Generations: allGens}
		var err error
		var stageStatus int
		stageStatus, _, err = s.postProto(ctx, "/api/v1/generations:export", req)
		if stageStatus != 0 {
			status = stageStatus
		}
		if err != nil {
			return httpretry.Preserve(err, operationalerr.New(operationalerr.Classify(status, err)))
		}
		delivered += len(allGens)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(allSteps) > 0 {
		req := &sigilv1.ExportWorkflowStepsRequest{WorkflowSteps: allSteps}
		var err error
		var stageStatus int
		stageStatus, _, err = s.postProto(ctx, "/api/v1/workflow-steps:export", req)
		if stageStatus != 0 {
			status = stageStatus
		}
		if err != nil {
			return httpretry.Preserve(err, operationalerr.New(operationalerr.Classify(status, err)))
		}
		delivered += len(allSteps)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(allScores) > 0 {
		req := &sigilv1.ExportScoresRequest{Scores: allScores}
		var err error
		var response []byte
		var body []byte
		body, err = marshalScoreRequest(req)
		if err == nil {
			var stageStatus int
			stageStatus, response, err = s.postBody(ctx, "/api/v1/scores:export", body)
			if stageStatus != 0 {
				status = stageStatus
			}
		}
		if err == nil && !scoresAccepted(response, allScores) {
			err = operationalerr.New(operationalerr.CodeRejected)
		}
		if err != nil {
			return httpretry.Preserve(err, operationalerr.New(operationalerr.Classify(status, err)))
		}
		delivered += len(allScores)
	}

	return nil
}

func (s *Sink) observe(ctx context.Context, items, status int, duration time.Duration, dryRun bool, err error) {
	if s.Observe == nil {
		return
	}
	s.Observe(ctx, pushhook.Event{
		Sink: "sigil", Items: items, Status: status, Duration: duration, DryRun: dryRun,
		ErrorCode: operationalerr.Classify(status, err),
	})
}

// Inventory returns the dry-run counters and operation names. Only meaningful when dryRun=true.
func (s *Sink) Inventory() Inventory {
	s.invOpMu.Lock()
	ops := make([]string, 0, len(s.invOpNames))
	for op := range s.invOpNames {
		ops = append(ops, op)
	}
	s.invOpMu.Unlock()
	sort.Strings(ops)
	return Inventory{
		Generations:    s.invGenerations.Load(),
		WorkflowSteps:  s.invWorkflowSteps.Load(),
		Scores:         s.invScores.Load(),
		OperationNames: ops,
	}
}

// postProto marshals msg as protojson and POSTs it to s.endpoint+path.
// The body is materialized once and reused across retry attempts.
func (s *Sink) postProto(ctx context.Context, path string, msg proto.Message) (int, []byte, error) {
	body, err := jsonMarshal.Marshal(msg)
	if err != nil {
		return 0, nil, fmt.Errorf("protojson marshal: %w", err)
	}
	return s.postBody(ctx, path, body)
}

// marshalScoreRequest bridges the vendored protobuf's legacy has_passed presence sentinel to the
// current strict HTTP contract. The server rejects unknown fields and represents optional passed
// directly: when HasPassed is true, passed must be present even when false.
func marshalScoreRequest(req *sigilv1.ExportScoresRequest) ([]byte, error) {
	body, err := jsonMarshal.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("protojson marshal: %w", err)
	}
	var wire struct {
		Scores []map[string]json.RawMessage `json:"scores"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		return nil, fmt.Errorf("decode score request: %w", err)
	}
	if len(wire.Scores) != len(req.Scores) {
		return nil, fmt.Errorf("score request count changed during marshal: got %d want %d", len(wire.Scores), len(req.Scores))
	}
	for i, score := range req.Scores {
		delete(wire.Scores[i], "has_passed")
		if score.GetHasPassed() {
			if score.GetPassed() {
				wire.Scores[i]["passed"] = json.RawMessage("true")
			} else {
				wire.Scores[i]["passed"] = json.RawMessage("false")
			}
		}
	}
	return json.Marshal(wire)
}

// postBody POSTs one already-materialized JSON request body. Materializing before the retry loop
// guarantees every attempt carries identical ids and optional-field presence.
func (s *Sink) postBody(ctx context.Context, path string, body []byte) (int, []byte, error) {
	if err := ctx.Err(); err != nil {
		return 0, nil, err
	}

	url := s.endpoint + path
	var lastBody []byte

	lastStatus, err := s.delivery.Policy(s.policy).DoStatus(ctx, func(ctx context.Context) (int, error) {
		lastBody = nil
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return 0, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", s.auth)
		if s.tenantID != "" {
			req.Header.Set("X-Scope-OrgID", s.tenantID)
		}

		return s.delivery.Send(ctx, s.hc, req, func(resp *http.Response) (int, error) {
			responseBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBodyBytes+1))
			if err != nil {
				return resp.StatusCode, err
			}
			if len(responseBody) > maxResponseBodyBytes {
				return resp.StatusCode, fmt.Errorf("sigil ingest response exceeds %d bytes", maxResponseBodyBytes)
			}
			lastBody = responseBody

			if resp.StatusCode >= 300 {
				return resp.StatusCode, fmt.Errorf("sigil ingest returned HTTP %d", resp.StatusCode)
			}
			return resp.StatusCode, nil
		})
	})
	return lastStatus, lastBody, err
}

// validateScores rejects the reserved server-owned namespaces before any stage
// is sent. Folding matches backend eval.IsReserved (bc963fb09), not ASCII-only
// prefix matching: database collation also ignores accents/width/invisibles.
func validateScores(scores []nativesigil.Score) error {
	for _, score := range scores {
		id := strings.TrimSpace(score.ScoreID)
		if id == "" || utf8.RuneCountInString(id) > 128 {
			return fmt.Errorf("sigil: score_id must contain 1..128 characters")
		}
		for _, value := range []string{id, score.RuleID, score.ScoreKey, score.Source.Kind} {
			var folded strings.Builder
			for _, r := range norm.NFKD.String(value) {
				if unicode.In(r, unicode.Mn, unicode.Me, unicode.Mc, unicode.Cf, unicode.Cc, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) {
					continue
				}
				folded.WriteRune(unicode.ToLower(r))
			}
			if strings.HasPrefix(strings.TrimSpace(folded.String()), "__grafana_") {
				return fmt.Errorf("sigil: score uses a reserved Grafana identifier")
			}
		}
		if score.ReportRole != "" && score.ReportRole != "primary_verdict" && score.ReportRole != "diagnostic" {
			return fmt.Errorf("sigil: invalid score report_role")
		}
	}
	return nil
}

// scoresAccepted verifies the documented per-item acknowledgement. A 202 only
// means the endpoint accepted the request; rejected items are delivery loss.
// Duplicates are successful idempotent delivery after a transport retry.
func scoresAccepted(body []byte, requested []*sigilv1.ScoreItem) bool {
	var response sigilv1.ExportScoresResponse
	if err := protojson.Unmarshal(body, &response); err != nil {
		return false
	}
	if len(response.Results) != len(requested) || response.GetRejected() != 0 || response.GetAccepted()+response.GetDuplicates() != int32(len(requested)) {
		return false
	}
	wantIDs := make(map[string]int, len(requested))
	for _, score := range requested {
		wantIDs[score.GetScoreId()]++
	}
	for _, result := range response.Results {
		if !result.GetAccepted() && result.GetStatus() != "duplicate" {
			return false
		}
		id := result.GetScoreId()
		if wantIDs[id] == 0 {
			return false
		}
		wantIDs[id]--
	}
	for _, remaining := range wantIDs {
		if remaining != 0 {
			return false
		}
	}
	return true
}
