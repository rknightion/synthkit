// SPDX-License-Identifier: AGPL-3.0-only

// Package callfacts holds read-only Teams call facts shared by Graph2OTel projections.
package callfacts

import (
	"iter"
	"net/netip"
	"strings"
	"time"
)

// Call is the source event, shared by the record, phone reports and voice-app
// reports. Consumers must treat it and its children as read-only.
type Call struct {
	ID, Type, SiteID string
	Start, End       time.Time
	Modalities       []string
	JoinWebURL       string
	Organizer        Identity
	Roster           []Participant
	Sessions         []Session
	Phone            *PhoneCall
}

// Identity carries the entity identity rather than the participant row key.
type Identity struct {
	ID, DisplayName, UPN, Kind string
}

// Participant is one participants_v2 row, with its own key.
type Participant struct {
	ID       string
	Identity Identity
}

// PhoneRoute separates the PSTN and Direct Routing report populations.
type PhoneRoute string

const (
	CallingPlan     PhoneRoute = "calling_plan"
	OperatorConnect PhoneRoute = "operator_connect"
	DirectRouting   PhoneRoute = "direct_routing"
)

// PhoneCall describes the phone leg. Its report keys are kept separate from
// the call-record ID and are never reminted in report projections. Subscriber
// and ResourceAccount are mutually exclusive assignment endpoints. The account
// is not a config object or an answering agent and is known even on setup failure.
type PhoneCall struct {
	Route                          PhoneRoute
	Inbound                        bool
	From, To                       string
	Subscriber, ResourceAccount    Identity
	TrunkID, TrunkFQDN             string
	ReportID, RoutingCorrelationID string
	IsServiceNumber                bool
	RoutingResult                  *RoutingResult
	VoiceApp                       *VoiceAppCall
}

// RoutingResult is the selected trunk's source outcome. A non-successful
// attempt is announced but does not publish a connected call-record version.
type RoutingResult struct {
	Successful bool
	SIPCode    int
	Phrase     string
}

// VoiceAppRoute is shared inventory for an inbound service number. A route
// may use an attendant, a queue or both, with the same IDs as config twins.
type VoiceAppRoute struct {
	SiteID, Number   string
	Attendant, Queue Identity
}

// VoiceAppCall identifies the published report legs, not a second call.
// Start and End bound the budget for those legs; each leg has its own times.
type VoiceAppCall struct {
	Attendant, Queue       Identity
	ConferenceID, DialogID string
	Start, End             time.Time
}

// Session and Segment retain endpoint and failure evidence even if they have no media.
type Session struct {
	ID             string
	Caller, Callee Endpoint
	Failure        *Failure
	Segments       []Segment
}

// Segment bounds the default media times and can override a session endpoint.
type Segment struct {
	ID             string
	Start, End     time.Time
	Caller, Callee *Endpoint
	Failure        *Failure
	Media          []Media
}

// Media holds one raw Graph media label and the two sides' shared observations.
type Media struct {
	Label                        string
	CallerNetwork, CalleeNetwork Network
	CallerDevice, CalleeDevice   Device
	Streams                      []Stream
}

// Stream preserves direction and optional measurements without normalising wire text.
type Stream struct {
	ID, Direction string
	Start, End    time.Time
	Measurements  Measurements
}

// Measurements uses milliseconds for latency, fractions for loss and the
// Graph units for frame and packet counts. Nil means not measured.
type Measurements struct {
	AverageRTTMs, MaxRTTMs                     *float64
	AverageJitterMs, MaxJitterMs               *float64
	AverageAudioJitterMs, MaxAudioJitterMs     *float64
	AverageLoss, MaxLoss, PostFECLoss          *float64
	VideoFrameRate, ReceivedFrameRate          *float64
	VideoFrameLossPercent, VideoPacketLoss     *float64
	AverageAudioDegradation, LowFrameRateRatio *float64
	AverageConcealed, MaxConcealed             *float64
	PacketUtilization, AverageBandwidthBPS     *int64
	AudioFECUsed                               *bool
	AudioCodec, VideoCodec                     string
}

// Endpoint is the identity, client and optional feedback before enrichment.
type Endpoint struct {
	Identity   Identity
	Agent      Agent
	DeviceName string
	Feedback   *Feedback
}

// Agent retains the Graph user-agent spellings; metric buckets are a projection.
type Agent struct {
	Header, Platform, ProductFamily, Version, Role, AzureAppID, ApplicationID string
}

// Failure retains the raw Graph stage and reason.
type Failure struct{ Stage, Reason string }

// Feedback is shared by a session side and may appear on several streams.
type Feedback struct {
	Rating, Text string
	Tokens       map[string]bool
}

// Network carries address evidence used to enrich a side, not invented location tags.
type Network struct {
	IP, Subnet, ReflexiveIP, RelayIP                                      string
	ConnectionType, Transport                                             string
	BandwidthLowRatio, DelayRatio, SentQualityRatio, ReceivedQualityRatio *float64
	WiFiBand, WiFiRadio, WiFiBSSID                                        string
	WiFiChannel, WiFiSignal, WiFiBattery                                  *int64
	WiFiMicrosoftDriver, WiFiMicrosoftDriverVersion                       string
	WiFiVendorDriver, WiFiVendorDriverVersion                             string
	TraceRoute                                                            []Hop
}

// Hop retains the Graph trace-route JSON fields and optional values.
type Hop struct {
	Count *int64 `json:"hopCount,omitempty"`
	IP    string `json:"ipAddress,omitempty"`
	RTT   string `json:"roundTripTime,omitempty"`
}

// Device retains the Graph JSON field spellings, including cpuInsufficent.
type Device struct {
	CaptureName           string   `json:"captureDeviceName,omitempty"`
	CaptureDriver         string   `json:"captureDeviceDriver,omitempty"`
	RenderName            string   `json:"renderDeviceName,omitempty"`
	RenderDriver          string   `json:"renderDeviceDriver,omitempty"`
	CaptureNotFunctioning *float64 `json:"captureNotFunctioningEventRatio,omitempty"`
	CPUInsufficient       *float64 `json:"cpuInsufficentEventRatio,omitempty"`
	Clipping              *float64 `json:"deviceClippingEventRatio,omitempty"`
	Glitch                *float64 `json:"deviceGlitchEventRatio,omitempty"`
	Howling               *int64   `json:"howlingEventCount,omitempty"`
	InitialSignalRMS      *float64 `json:"initialSignalLevelRootMeanSquare,omitempty"`
	LowSpeech             *float64 `json:"lowSpeechLevelEventRatio,omitempty"`
	LowSpeechToNoise      *float64 `json:"lowSpeechToNoiseEventRatio,omitempty"`
	MicGlitch             *float64 `json:"micGlitchRate,omitempty"`
	ReceivedNoise         *int64   `json:"receivedNoiseLevel,omitempty"`
	ReceivedSignal        *int64   `json:"receivedSignalLevel,omitempty"`
	RenderMute            *float64 `json:"renderMuteEventRatio,omitempty"`
	RenderNotFunctioning  *float64 `json:"renderNotFunctioningEventRatio,omitempty"`
	RenderZeroVolume      *float64 `json:"renderZeroVolumeEventRatio,omitempty"`
	SentNoise             *int64   `json:"sentNoiseLevel,omitempty"`
	SentSignal            *int64   `json:"sentSignalLevel,omitempty"`
	SpeakerGlitch         *float64 `json:"speakerGlitchRate,omitempty"`
}

// Site is the tenant's subnet inventory, not the call's declared arrival site.
type Site struct {
	ID, Name, Country   string
	Location            *time.Location
	Latitude, Longitude float64
	Subnets             []netip.Prefix
}

// Side is an enriched endpoint on the caller or callee side, independent of sender direction.
type Side struct {
	Endpoint
	Network
	Device
	Site                Site
	SiteMatch           string
	IdentityScope       string
	IPClass             string
	RelayAddressPresent bool
}

// StreamObservation is one flattened, classified stream. Start and End are resolved
// from segment times when stream times are absent. Call and metric logs use this same value.
type StreamObservation struct {
	SessionID, SegmentID string
	Stream
	Media, MediaLabel              string
	Caller, Callee                 Side
	SessionFailure, SegmentFailure *Failure
	Verdict                        Verdict
}

// Sender returns the sender for a known Graph direction and no evidence otherwise.
func (s StreamObservation) Sender() (Side, bool) {
	switch strings.ToLower(s.Direction) {
	case "callertocallee":
		return s.Caller, true
	case "calleetocaller":
		return s.Callee, true
	default:
		return Side{}, false
	}
}

// ParticipantCounts counts keyed rows once but retains separate unkeyed observations.
type ParticipantCounts struct {
	Total, Users, Guests, PSTN, Apps, Devices, Unknown int
}

// Verdict is the CQD stream health and any causal evidence used to decide it.
type Verdict struct {
	Health, Cause string
	Evidence      *Evidence
}

// Evidence records the original measurement and classifier threshold.
type Evidence struct {
	Metric           string
	Value, Threshold float64
}

// Rollup is the call verdict and the worst observed measurements.
type Rollup struct {
	Health, DominantTransport            string
	PoorStreams                          int
	WorstRTTMs, WorstJitterMs, WorstLoss *float64
	SharedReflexiveIP                    bool
}

// Record is the assessed read model for one complete or incomplete version.
// Clients and failures can include evidence outside the dated streams.
type Record struct {
	Organizer Identity
	Roster    []Participant
	Counts    ParticipantCounts
	Streams   []StreamObservation
	Failures  []Failure
	Clients   []Agent
	Rollup    Rollup
}

// DatedStreams yields the same dated observations used by the log projector.
func (r Record) DatedStreams() iter.Seq[StreamObservation] {
	return func(yield func(StreamObservation) bool) {
		for _, s := range r.Streams {
			if !s.Start.IsZero() && !yield(s) {
				return
			}
		}
	}
}

// Version is a published snapshot. AvailableAt is its earliest eligible poll;
// an overdue release is observed at the actual collection tick instead.
type Version struct {
	Call        *Call
	Number      int64
	AvailableAt time.Time
	Record      Record
}

// Cohort is the ready, read-only call evidence for a single resume edge.
// It does not describe coverage of the ordinary source window.
type Cohort struct {
	Calls    []*Call
	Versions []Version
}

// Batch contains newly generated calls (ordered by Start) and newly collectible
// versions. Consumers share each batch without additional source draws.
type Batch struct {
	Calls    []*Call
	Versions []Version
	Source   SourceBatch
	// Edge is optional caller-provided evidence for the current prepared tick only.
	// Eligible projectors may consume it once, without carrying it forward or changing Source.
	Edge *Cohort
}

// SourceBatch records which source minutes this batch transfers, even when no
// calls arrive. (From, Through] is the interval of possible call start times;
// equal bounds mean no new minutes. Origin is the first source boundary of the
// process, before any draws. Receivers compare From with their own last Through
// (or Origin on first receipt) to detect missing input, not missing delivery.
type SourceBatch struct {
	Origin, From, Through time.Time
}
