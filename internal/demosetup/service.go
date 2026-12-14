// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"context"
	"errors"
	"log"
	"strings"

	"github.com/rknightion/synthkit/internal/config"
	"github.com/rknightion/synthkit/internal/sigil"
	sigilsink "github.com/rknightion/synthkit/internal/sink/sigil"
)

type Service struct {
	readers readerTurns
	ratings sigil.ConversationRatingWriter
	guard   *Guard
	otlp    string
	faro    bool
}

type Report struct {
	Feedback       FeedbackStatus   `json:"feedback"`
	Review         string           `json:"review"`
	Evaluation     EvaluationStatus `json:"evaluation"`
	Generator      GeneratorStatus  `json:"generator"`
	Enabled        bool             `json:"enabled"`
	Destination    string           `json:"destination,omitempty"`
	Agent          string           `json:"agent"`
	Guard          GuardStatus      `json:"guard"`
	Redaction      RedactionStatus  `json:"redaction"`
	KnowledgeGraph string           `json:"knowledge_graph"`
	Mapping        string           `json:"mapping"`
	SpanMetrics    string           `json:"span_metrics"`
	ServiceGraph   string           `json:"service_graph"`
	Frontend       string           `json:"frontend"`
	Conversations  string           `json:"conversations"`
}

func New(cfg *config.Config) (*Service, error) {
	if cfg.DryRun || strings.TrimSpace(cfg.ControlToken) == "" || cfg.SigilTenantID == "" || cfg.OTLPUser != cfg.SigilTenantID {
		return nil, errors.New("demo setup requires authenticated live delivery to one stack")
	}
	origin, err := httpsOrigin(strings.TrimSuffix(strings.TrimRight(cfg.OTLPEndpoint, "/"), "/otlp"))
	if err != nil {
		return nil, err
	}
	g, err := NewGuard(cfg.DemoGrafanaURL, cfg.DemoGrafanaToken, cfg.SigilEndpoint, cfg.SigilTenantID, cfg.SigilToken)
	if err != nil {
		return nil, err
	}
	ratings, err := sigilsink.NewRatings(g.endpoint, g.tenant, cfg.SigilToken)
	if err != nil {
		return nil, errors.New("invalid demo ratings destination")
	}
	return &Service{ratings: ratings, guard: g, otlp: origin, faro: cfg.RUMEnabled()}, nil
}

func (s *Service) checkDestination(ctx context.Context) error {
	settings, err := s.guard.admin.pluginSettings(ctx)
	if err != nil {
		return err
	}
	origin, err := httpsOrigin(settings.JSONData.OTLPURL)
	if err != nil || !strings.EqualFold(origin, s.otlp) {
		return errors.New("unexpected OTLP origin")
	}
	return settings.checkDestination(s.guard.tenant, s.guard.endpoint)
}

func (s *Service) Run(ctx context.Context, action, revision string) (Report, error) {
	a := s.guard.admin
	out := Report{
		Evaluation: EvaluationStatus{State: "unavailable"},
		Review:     "unavailable",
		Enabled:    true, Destination: a.origin, Agent: "Unable to verify the delivery destination",
		Guard: GuardStatus{State: "unavailable"}, Generator: GeneratorStatus{State: "unavailable"},
		Redaction: RedactionStatus{State: "unavailable", RuleID: redactionRuleID, AgentName: redactionAgent},
		Mapping:   "unavailable", KnowledgeGraph: "Unchecked", SpanMetrics: "Unchecked",
		ServiceGraph: "Unchecked", Frontend: "Unchecked", Conversations: "Unchecked",
	}
	err := s.checkDestination(ctx)
	if err != nil {
		if action == "check" {
			return out, nil
		}
		return out, err
	}
	out.Agent = "Enabled and matched to the configured tenant and endpoints"
	out.KnowledgeGraph = a.graphStatus(ctx)
	switch action {
	case "redaction":
		out.Redaction, err = s.guard.ApplyRedaction(ctx)
	case "exercise-redaction":
		out.Redaction, err = s.guard.ExerciseRedaction(ctx)
	case "guard":
		out.Guard, err = s.guard.Apply(ctx)
	case "exercise":
		out.Guard, err = s.guard.Exercise(ctx)
	case "feedback":
		err = s.sendFeedback(ctx)
		out.Feedback.Verified = err == nil
	case "review":
		err = s.prepareReview(ctx)
		if err == nil {
			out.Review = "ready"
		}
	case "evaluation":
		out.Evaluation, err = a.evaluation(ctx, s.guard.tenant, true)
	case "generator":
		out.Generator, err = a.ApplyGenerator(ctx, revision)
	case "graph":
		if out.KnowledgeGraph != "Enabled" {
			return out, errors.New("the Knowledge Graph is unavailable")
		}
		err = a.applyMapping(ctx)
	case "check":
	default:
		return out, errors.New("unknown setup action")
	}
	if err != nil {
		return out, err
	}
	out.Feedback.Available = len(s.readers.pair(false))
	if action != "guard" && action != "exercise" {
		if status, e := s.guard.Check(ctx); e == nil {
			out.Guard = status
		}
	}
	if action != "redaction" && action != "exercise-redaction" {
		if status, e := s.guard.CheckRedaction(ctx); e == nil {
			out.Redaction = status
		}
	}
	if out.KnowledgeGraph == "Enabled" {
		out.Mapping = a.mapping(ctx)
	}
	out.SpanMetrics = a.metric(ctx, spanQuery)
	out.ServiceGraph = a.metric(ctx, graphQuery)
	out.Frontend = "Faro credentials missing"
	if s.faro {
		out.Frontend = a.frontend(ctx)
	}
	out.Conversations = a.generations(ctx)
	if action != "generator" {
		out.Generator, _ = a.CheckGenerator(ctx)
	}
	if action != "evaluation" {
		out.Evaluation, _ = a.evaluation(ctx, s.guard.tenant, false)
	}
	if action != "review" {
		out.Review = s.reviewState(ctx)
	}
	if action == "check" && (out.Generator.State == "missing" || out.Guard.State == "missing" || out.Mapping == "missing") {
		log.Printf("WARN demo setup: review the destination in Global controls (Cloud generator %s, guard %s, mapping %s)", out.Generator.State, out.Guard.State, out.Mapping)
	}
	return out, nil
}
