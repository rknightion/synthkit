// SPDX-License-Identifier: AGPL-3.0-only

// Package-internal delivery core shared by every OTLP signal sink (traces now; metrics
// next; logs later). It owns gzip + the Alloy-aligned retry policy + the self-obs push
// hook, so each signal sink is just an encoder + a call to post(). This is the seam that
// lets logs reuse the same delivery without rework.
package otlp

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/operationalerr"
	"github.com/rknightion/synthkit/internal/pushhook"
	"github.com/rknightion/synthkit/internal/sink/httpretry"
	"github.com/rknightion/synthkit/internal/sink/internal/gzipbody"
)

type egress struct {
	url      string
	auth     string
	hc       *http.Client
	delivery httpretry.Delivery
	sinkName string // pushhook attribution: "otlp" (traces) | "otlpmetrics"
}

// newEgress builds the delivery core. signalPath is the OTLP suffix ("/v1/traces",
// "/v1/metrics"); the HTTP client timeout matches Alloy's otlphttp default (30s).
func newEgress(endpoint, signalPath, user, token, sinkName string) egress {
	return egress{
		url:      strings.TrimRight(endpoint, "/") + signalPath,
		auth:     "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+token)),
		hc:       &http.Client{Timeout: 30 * time.Second},
		delivery: httpretry.DefaultDelivery(),
		sinkName: sinkName,
	}
}

// SetDelivery configures all three shared-OTLP lanes before use.
func (s *Sink) SetDelivery(d httpretry.Delivery)        { s.eg.setDelivery(d) }
func (s *MetricsSink) SetDelivery(d httpretry.Delivery) { s.eg.setDelivery(d) }
func (s *LogsSink) SetDelivery(d httpretry.Delivery)    { s.eg.setDelivery(d) }
func (e *egress) setDelivery(d httpretry.Delivery)      { e.delivery = d; d.ConfigureClient(e.hc) }

// post gzips a pre-serialised ExportXServiceRequest body and ships it with the Alloy-aligned
// OTLP retry policy, firing obs once (nil obs ⇒ no hook). items is the signal-item count
// (spans or datapoints); blueprint is recovered by the caller from the first resource.
func (e egress) post(ctx context.Context, body []byte, items int, blueprint string, obs pushhook.Observer) error {
	gz, err := gzipbody.Encode(body)
	if err != nil {
		return fmt.Errorf("otlp %s: gzip: %w", e.sinkName, err)
	}
	_, err = e.postGzip(ctx, gz, items, blueprint, obs, false)
	return err
}

// postGzip keeps one push outcome per body and retry series. For native logs
// (submittedOnly), a body that never reached client.Do does not count as a push;
// the caller reports that failure separately. Other signals keep legacy accounting.
func (e egress) postGzip(ctx context.Context, gz []byte, items int, blueprint string, obs pushhook.Observer, submittedOnly bool) (bool, error) {
	var start time.Time
	if obs != nil {
		start = time.Now()
	}
	var lastStatus, terminalStatus int
	var submitted bool
	ack := pushhook.Acknowledgement{Status: pushhook.AckUnknown}
	retryErr := e.delivery.Policy(httpretry.OTLPPolicy()).Do(ctx, func(rctx context.Context) (int, error) {
		httpReq, err := http.NewRequestWithContext(rctx, http.MethodPost, e.url, bytes.NewReader(gz))
		if err != nil {
			return 0, fmt.Errorf("otlp %s: build request: %w", e.sinkName, err)
		}
		httpReq.Header.Set("Content-Type", "application/x-protobuf")
		httpReq.Header.Set("Content-Encoding", "gzip")
		httpReq.Header.Set("Authorization", e.auth)
		attemptAck := pushhook.Acknowledgement{Status: pushhook.AckUnknown}
		status, sent, err := e.delivery.SendTracked(rctx, e.hc, httpReq, func(resp *http.Response) (int, error) {
			if resp.StatusCode/100 != 2 {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
				return resp.StatusCode, fmt.Errorf("otlp %s: HTTP %d", e.sinkName, resp.StatusCode)
			}
			var err error
			attemptAck, err = otlpAcknowledgement(resp, e.sinkName, items)
			return resp.StatusCode, err
		})
		terminalStatus = status
		submitted = submitted || sent
		if (submittedOnly && sent) || (!submittedOnly && status != 0) {
			lastStatus = status
		}
		if !submittedOnly || sent {
			ack = attemptAck
		}
		return status, err
	})
	code := operationalerr.Classify(lastStatus, retryErr)
	if submittedOnly {
		// A refused retry may end the series without a new HTTP outcome. Keep
		// request evidence separate from the terminal error's classification.
		code = operationalerr.Classify(terminalStatus, retryErr)
		if ctxErr := ctx.Err(); ctxErr != nil && errors.Is(retryErr, ctxErr) {
			code = operationalerr.CodeOf(ctxErr)
		}
	}
	if obs != nil && (!submittedOnly || submitted) {
		obs(ctx, pushhook.Event{
			Sink: e.sinkName, Blueprint: blueprint, Items: items,
			Bytes: len(gz), Status: lastStatus, Duration: time.Since(start),
			ErrorCode: code, Acknowledgement: ack,
		})
	}
	return submitted, httpretry.Preserve(retryErr, operationalerr.New(code))
}
