// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"strings"

	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
)

const (
	good         = "good"
	poor         = "poor"
	unclassified = "unclassified"

	// Pinned graph2otel internal/teams/quality/thresholds.go (752c2ae).
	minPackets       = 500
	audioRTTMs       = 500
	audioPacketLoss  = 0.1
	audioJitterMs    = 30
	videoFrameLoss   = 50
	videoFrameRate   = 7
	videoPostFECLoss = 0.15
	vbssFrameRate    = 1
)

// ClassifyStream applies the pinned graph2otel CQD defaults to a raw media label.
func ClassifyStream(label string, m callfacts.Measurements) callfacts.Verdict {
	noMetrics := callfacts.Verdict{Health: unclassified, Cause: "no_metrics"}
	media := mediaKind(label)
	switch media {
	case "sharing":
		if sharingKind(label) == "vbss" && strings.EqualFold(m.VideoCodec, "h264s") {
			return qualityRule{"frame_rate", "video_frame_rate", m.VideoFrameRate, vbssFrameRate, true}.test()
		}
		return callfacts.Verdict{Health: unclassified, Cause: "unsupported_sharing_stats"}
	case "audio", "video":
		if m.PacketUtilization == nil {
			return noMetrics
		}
		if *m.PacketUtilization <= minPackets {
			return evidenceVerdict(unclassified, "low_packet_utilisation", "packet_utilization", float64(*m.PacketUtilization), minPackets)
		}
	default:
		return callfacts.Verdict{Health: unclassified, Cause: "unsupported_media"}
	}

	if media == "video" {
		// A measured zero wins over any fallback, exactly like any nonzero value.
		for _, rule := range [...]qualityRule{
			{"frame_loss", "video_frame_loss_percent", m.VideoFrameLossPercent, videoFrameLoss, false},
			{"frame_rate", "video_frame_rate", m.VideoFrameRate, videoFrameRate, true},
			{"post_fec_loss", "post_fec_packet_loss_rate", m.PostFECLoss, videoPostFECLoss, false},
		} {
			if rule.value != nil {
				return rule.test()
			}
		}
		return noMetrics
	}

	result := noMetrics
	for _, rule := range [...]qualityRule{
		{"rtt", "average_rtt_ms", m.AverageRTTMs, audioRTTMs, false},
		{"packet_loss", "average_packet_loss_rate", m.AverageLoss, audioPacketLoss, false},
		{"jitter", "average_jitter_ms", m.AverageJitterMs, audioJitterMs, false},
	} {
		if rule.value == nil {
			continue
		}
		result = rule.test()
		if result.Health == poor {
			return result
		}
	}
	return result
}

type qualityRule struct {
	cause, metric string
	value         *float64
	threshold     float64
	minimum       bool
}

func (r qualityRule) test() callfacts.Verdict {
	if r.value == nil {
		return callfacts.Verdict{Health: unclassified, Cause: "no_metrics"}
	}
	if r.minimum && *r.value < r.threshold || !r.minimum && *r.value > r.threshold {
		return evidenceVerdict(poor, r.cause, r.metric, *r.value, r.threshold)
	}
	return callfacts.Verdict{Health: good}
}

func evidenceVerdict(health, cause, metric string, value, threshold float64) callfacts.Verdict {
	return callfacts.Verdict{Health: health, Cause: cause, Evidence: &callfacts.Evidence{Metric: metric, Value: value, Threshold: threshold}}
}

func mediaKind(label string) string {
	switch strings.ToLower(label) {
	case "audio", "main-audio":
		return "audio"
	case "video", "main-video":
		return "video"
	case "screensharing", "applicationsharing", "main-appsharing", "main-applicationsharing", "videobasedscreensharing", "vbss", "main-vbss":
		return "sharing"
	case "data":
		return "data"
	default:
		return "unknown"
	}
}

func sharingKind(label string) string {
	switch strings.ToLower(label) {
	case "applicationsharing", "main-appsharing", "main-applicationsharing":
		return "rdp"
	case "videobasedscreensharing", "vbss", "main-vbss":
		return "vbss"
	default:
		return ""
	}
}
