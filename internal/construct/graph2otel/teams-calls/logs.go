// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"iter"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	maxTextBytes = 512
	maxJoinBytes = 4096
	maxJSONBytes = 2048
	maxHops      = 32
)

type attributes map[string]any

// ProjectLogs yields the source event name beside the typed OTLP log. The
// envelope adapter supplies collection time, tenant, transport and resources.
// Source: graph2otel internal/collectors/teams/callrecords/logs.go at 752c2ae.
func ProjectLogs(tenantID string, v callfacts.Version) iter.Seq2[string, otlp.LogRecord] {
	return func(yield func(string, otlp.LogRecord) bool) {
		if v.Call == nil || v.Call.Start.IsZero() || !yield("teams.call", callLog(v)) {
			return
		}
		for s := range v.Record.DatedStreams() {
			if !yield("teams.call_stream", streamLog(v, s)) {
				return
			}
		}
		if len(v.Record.Roster) == 0 {
			return
		}
		// Same time and body can coalesce in Loki. The digest distinguishes
		// source rows, not their positions in a reordered response.
		key := strconv.Quote(tenantID) + ":" + v.Call.ID + ":" + strconv.FormatInt(v.Number, 10)
		digest := sha256.Sum256([]byte(key))
		prefix := "Teams call participant " + hex.EncodeToString(digest[:16]) + "/"
		unkeyed := make(map[[32]byte]int)
		for _, row := range v.Record.Roster {
			a := baseAttrs(v)
			a.text("participant_id", row.ID, maxTextBytes)
			a.identity("", row.Identity)
			rowDigest := sha256.Sum256([]byte("row:" + row.ID))
			ordinal := 1
			if row.ID == "" {
				data, _ := json.Marshal(a) // roster attributes are JSON scalars
				rowDigest = sha256.Sum256(append([]byte("observation:"), data...))
				unkeyed[rowDigest]++
				ordinal = unkeyed[rowDigest]
			}
			body := prefix + hex.EncodeToString(rowDigest[:16]) + "/" + strconv.Itoa(ordinal)
			if !yield("teams.call_participant", infoLog(v.Call.Start, body, a)) {
				return
			}
		}
	}
}

func baseAttrs(v callfacts.Version) attributes {
	a := attributes{"version": v.Number}
	a.text("call_id", v.Call.ID, maxTextBytes)
	return a
}

func callLog(v callfacts.Version) otlp.LogRecord {
	c, r := v.Call, v.Record
	a := baseAttrs(v)
	a.text("call_type", c.Type, maxTextBytes)
	a.text("join_web_url", c.JoinWebURL, maxJoinBytes)
	if len(c.Modalities) != 0 {
		a.json("modalities", c.Modalities)
	}
	a.identity("organizer_", r.Organizer)
	a.times(c.Start, c.End)
	if !c.End.IsZero() && !c.End.Before(c.Start) {
		a["duration_seconds"] = c.End.Sub(c.Start).Seconds()
	}
	n, q := r.Counts, r.Rollup
	a["participant_count"], a["participant_users"], a["participant_guests"] = n.Total, n.Users, n.Guests
	a["participant_pstn"], a["participant_apps"], a["participant_devices"], a["participant_unknown"] = n.PSTN, n.Apps, n.Devices, n.Unknown
	a["call_health"], a["poor_stream_count"] = q.Health, q.PoorStreams
	put(a, "worst_rtt_ms", q.WorstRTTMs)
	put(a, "worst_jitter_ms", q.WorstJitterMs)
	put(a, "worst_packet_loss_rate", q.WorstLoss)
	a.text("dominant_transport", q.DominantTransport, maxTextBytes)
	if q.SharedReflexiveIP {
		a["shared_reflexive_ip"] = true
	}
	return infoLog(c.Start, "Teams call", a)
}

func streamLog(v callfacts.Version, s callfacts.StreamObservation) otlp.LogRecord {
	a := baseAttrs(v)
	m := s.Measurements
	a["media"] = s.Media
	a.texts("", "session_id", s.SessionID, "segment_id", s.SegmentID, "stream_id", s.ID,
		"media_label", s.MediaLabel, "direction", s.Direction, "audio_codec", m.AudioCodec, "video_codec", m.VideoCodec)
	a.times(s.Start, s.End)
	put(a, "average_rtt_ms", m.AverageRTTMs)
	put(a, "max_rtt_ms", m.MaxRTTMs)
	put(a, "average_jitter_ms", m.AverageJitterMs)
	put(a, "max_jitter_ms", m.MaxJitterMs)
	put(a, "average_audio_network_jitter_ms", m.AverageAudioJitterMs)
	put(a, "max_audio_network_jitter_ms", m.MaxAudioJitterMs)
	put(a, "average_packet_loss_rate", m.AverageLoss)
	put(a, "max_packet_loss_rate", m.MaxLoss)
	put(a, "post_fec_packet_loss_rate", m.PostFECLoss)
	put(a, "average_ratio_of_concealed_samples", m.AverageConcealed)
	put(a, "max_ratio_of_concealed_samples", m.MaxConcealed)
	put(a, "average_bandwidth_estimate_bps", m.AverageBandwidthBPS)
	if m.AudioFECUsed != nil {
		// The pinned mapper uses telemetry.SetBool here, unlike its native bool flags.
		a["audio_fec_used"] = strconv.FormatBool(*m.AudioFECUsed)
	}
	put(a, "video_frame_rate", m.VideoFrameRate)
	put(a, "received_frame_rate", m.ReceivedFrameRate)
	put(a, "video_frame_loss_percent", m.VideoFrameLossPercent)
	put(a, "video_packet_loss_rate", m.VideoPacketLoss)
	put(a, "average_audio_degradation", m.AverageAudioDegradation)
	put(a, "low_frame_rate_ratio", m.LowFrameRateRatio)
	put(a, "packet_utilization", m.PacketUtilization)
	q := s.Verdict
	a["stream_health"] = q.Health
	a.text("stream_health_cause", q.Cause, maxTextBytes)
	if e := q.Evidence; e != nil {
		a["stream_health_metric"], a["stream_health_value"], a["stream_health_threshold"] = e.Metric, e.Value, e.Threshold
	}
	if q.Health == poor {
		switch s.Direction {
		case "callerToCallee":
			a["caller_impact"], a["callee_impact"] = "impacting", "impacted"
		case "calleeToCaller":
			a["caller_impact"], a["callee_impact"] = "impacted", "impacting"
		}
	}
	a.side("caller_", s.Caller, s)
	a.side("callee_", s.Callee, s)
	if f := s.SessionFailure; f != nil {
		a.texts("session_failure_", "stage", f.Stage, "reason", f.Reason)
	}
	if f := s.SegmentFailure; f != nil {
		a.texts("segment_failure_", "stage", f.Stage, "reason", f.Reason)
	}
	return infoLog(s.Start, "Teams call media stream", a)
}

func (a attributes) side(p string, s callfacts.Side, stream callfacts.StreamObservation) {
	a.identity(p, s.Identity)
	client := s.Agent
	app := firstText(client.ApplicationID, client.AzureAppID)
	if app == "" && s.Identity.Kind == "app" {
		app = s.Identity.ID
	}
	a.texts(p, "user_agent", client.Header, "platform", client.Platform, "product_family", client.ProductFamily,
		"client_version", client.Version, "bot_role", client.Role, "app_id", app, "device_name", s.DeviceName)
	if f := s.Feedback; f != nil {
		a.texts(p, "feedback_rating", f.Rating, "feedback_text", f.Text)
		if len(f.Tokens) != 0 {
			a.json(p+"feedback_tokens", f.Tokens)
		}
	}
	a.text(p+"site", s.Site.Name, maxTextBytes)
	if s.Site.Name != "unmapped" {
		a.texts(p, "site_country", s.Site.Country, "site_match", s.SiteMatch)
		a[p+"site_latitude"], a[p+"site_longitude"] = s.Site.Latitude, s.Site.Longitude
	}
	a[p+"is_internal"] = s.IdentityScope == "internal"
	a[p+"identity_scope"] = firstText(s.IdentityScope, "unknown")
	a[p+"relay_address_present"] = s.RelayAddressPresent
	a.texts(p, "ip_class", s.IPClass, "ip_address", s.IP, "subnet", s.Subnet,
		"reflexive_ip_address", s.ReflexiveIP, "relay_ip_address", s.RelayIP, "connection_type", s.ConnectionType,
		"transport_protocol", s.Transport, "wifi_band", s.WiFiBand, "wifi_radio_type", s.WiFiRadio, "wifi_bssid", s.WiFiBSSID,
		"wifi_microsoft_driver", s.WiFiMicrosoftDriver, "wifi_microsoft_driver_version", s.WiFiMicrosoftDriverVersion,
		"wifi_vendor_driver", s.WiFiVendorDriver, "wifi_vendor_driver_version", s.WiFiVendorDriverVersion)
	put(a, p+"wifi_channel", s.WiFiChannel)
	put(a, p+"wifi_signal_strength", s.WiFiSignal)
	put(a, p+"wifi_battery_charge", s.WiFiBattery)
	put(a, p+"bandwidth_low_ratio", s.BandwidthLowRatio)
	put(a, p+"delay_event_ratio", s.DelayRatio)
	put(a, p+"sent_quality_event_ratio", s.SentQualityRatio)
	put(a, p+"received_quality_event_ratio", s.ReceivedQualityRatio)
	if len(s.TraceRoute) != 0 {
		a.traceRoute(p, s.TraceRoute)
	}
	if d := s.Device; d != (callfacts.Device{}) {
		d.CaptureName, d.CaptureDriver = a.clip(d.CaptureName, maxTextBytes), a.clip(d.CaptureDriver, maxTextBytes)
		d.RenderName, d.RenderDriver = a.clip(d.RenderName, maxTextBytes), a.clip(d.RenderDriver, maxTextBytes)
		a.json(p+"device", d)
	}
	transport := transportEvidence(stream, s.Transport)
	a.text(p+"transport_evidence", transport, maxTextBytes)
	issue := stream.Verdict.Health == poor || transport == "expected_udp"
	for _, flag := range [...]struct {
		name  string
		ratio *float64
	}{
		{"cpu_insufficient", s.Device.CPUInsufficient},
		{"device_glitch", s.Device.Glitch},
		{"low_speech_signal", s.Device.LowSpeech},
	} {
		if flag.ratio != nil {
			detected := *flag.ratio > 0
			a[p+flag.name] = detected
			issue = issue || detected
		}
	}
	if issue && strings.EqualFold(s.ConnectionType, "wifi") {
		a[p+"wifi_with_issue"] = true
	}
}

func transportEvidence(s callfacts.StreamObservation, transport string) string {
	if !strings.EqualFold(transport, "tcp") {
		return ""
	}
	switch {
	case s.Media == "audio", s.Media == "video", s.Media == "sharing" && sharingKind(s.MediaLabel) == "vbss":
		return "expected_udp"
	case s.Media == "sharing" && sharingKind(s.MediaLabel) == "rdp":
		return "expected_rdp_tcp"
	default:
		return ""
	}
}

func (a attributes) traceRoute(p string, hops []callfacts.Hop) {
	var b strings.Builder
	b.WriteByte('[')
	kept := 0
	for _, h := range hops[:min(len(hops), maxHops)] {
		raw, err := json.Marshal(h)
		if err != nil || b.Len()+len(raw)+2 > maxJSONBytes {
			break
		}
		if kept > 0 {
			b.WriteByte(',')
		}
		b.Write(raw)
		kept++
	}
	b.WriteByte(']')
	a[p+"trace_route_hops"] = b.String()
	if kept < len(hops) {
		a[p+"trace_route_hops_omitted"] = len(hops) - kept
	}
}

func (a attributes) identity(p string, id callfacts.Identity) {
	a.texts(p, "id", id.ID, "display_name", id.DisplayName, "user_principal_name", id.UPN, "identity_kind", id.Kind)
}

func (a attributes) times(start, end time.Time) {
	if !start.IsZero() {
		a["start_time"] = start.UTC().Format(time.RFC3339Nano)
	}
	if !end.IsZero() {
		a["end_time"] = end.UTC().Format(time.RFC3339Nano)
	}
}

func (a attributes) texts(p string, pairs ...string) {
	for i := 0; i < len(pairs); i += 2 {
		a.text(p+pairs[i], pairs[i+1], maxTextBytes)
	}
}

func (a attributes) text(key, value string, limit int) {
	if value != "" {
		a[key] = a.clip(value, limit)
	}
}

func (a attributes) clip(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	count, _ := a["text_fields_truncated"].(int)
	a["text_fields_truncated"] = count + 1
	for !utf8.RuneStart(value[limit]) {
		limit--
	}
	return value[:limit]
}

func (a attributes) json(key string, v any) {
	b, err := json.Marshal(v)
	if err != nil || len(b) > maxJSONBytes {
		a[key+"_omitted"] = true
		return
	}
	a[key] = string(b)
}

func put[T float64 | int64](a attributes, key string, value *T) {
	if value != nil {
		a[key] = *value
	}
}

func infoLog(ts time.Time, body string, a attributes) otlp.LogRecord {
	return otlp.LogRecord{Time: ts, Severity: otlp.SeverityInfo, SeverityText: "INFO", Body: body, Attrs: a}
}
