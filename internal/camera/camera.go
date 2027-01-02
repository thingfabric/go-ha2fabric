// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

// Package camera is the host of one Home Assistant camera on go-fabric's
// camera kit: the ports of the Camera device type's
// WebRtcTransportProvider and CameraAvStreamManagement servers, which
// go-hamapping's camera row declares as the consumer's (`ports: host`).
//
// The host relays signalling only. Home Assistant's WebRTC provider —
// go2rtc, or a camera integration with native WebRTC — produces the
// stream and runs the peer connection with the controller; the host
// carries the controller's offer and candidates to camera/webrtc/offer and
// camera/webrtc/candidate, and Home Assistant's answer and candidates back
// to the controller's WebRtcTransportRequestor through the kit's
// *camera.Provider signals (go-fabric docs/guides/camera.md:115-137 at
// v0.52.0). It never touches the media: the video, audio and snapshot
// streams it allocates are nominal, and a snapshot is Home Assistant's
// camera proxy still.
//
// It is the one package that imports go-fabric's cluster/camera: the
// signals are methods of *camera.Provider, and camera.ErrPayloadTooLarge
// is the one error a signal over UDP returns (docs/guides/camera.md:160-167
// at v0.52.0).
package camera

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg" // image.DecodeConfig reads the still's size
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	hamapping "sukramj.dev/go-hamapping"
	"sukramj.dev/go-hamqtt/model"
	gfcamera "thingfabric.dev/go-fabric/cluster/camera"
	csdef "thingfabric.dev/go-fabric/cluster/spec/cameraavstreammanagement"
	wpdef "thingfabric.dev/go-fabric/cluster/spec/webrtctransportprovider"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"

	"thingfabric.dev/go-ha2fabric/internal/ha"
)

// End reasons, WebRTCEndReasonEnum (connectedhomeip
// data_model/1.7/globals/Enums.xml:225-265 at 1dc3b69ed5e), the
// generated wpdef.WebRTCEndReasonEnum the ports take; go-fabric checks a
// controller's reason only against the highest value
// (cluster/camera/provider.go:836-851 at v0.52.0).
const (
	// ReasonICEFailed (0, Enums.xml:226: the media connection did not come
	// about) ends a session Home Assistant reported an error for, or whose
	// signal did not reach the controller.
	ReasonICEFailed = wpdef.WebRTCEndReasonIceFailed
	// ReasonUnknown (12, Enums.xml:262) ends the sessions of a camera that
	// went away: the entity left the bridge, its endpoint was replaced, or the
	// connection to Home Assistant dropped. The enum has no value closer to
	// it.
	ReasonUnknown = wpdef.WebRTCEndReasonUnknownReason
)

// NominalStreamID is the id of the host's one audio stream and of its first
// video and snapshot stream.
const NominalStreamID uint16 = 1

// MaxStreams bounds a camera's allocated video streams, and its snapshot
// streams. A request that no allocated stream covers gets one of its own, so
// that two controllers' wishes never meet in a stream neither asked for; the
// streams are stored, and only a controller's Deallocate gives one back. One
// per session the camera can hold is as many as can be in use.
const MaxStreams = MaxSessions

// Errors of the host.
var (
	// ErrSolicitOffer refuses SolicitOffer: Home Assistant's WebRTC API
	// takes the client's offer only (camera/webrtc.py:252-258 at
	// 2026.12.2, "offer" required).
	ErrSolicitOffer = errors.New("camera: Home Assistant takes the controller's offer only (ProvideOffer)")
	// ErrProvideAnswer refuses ProvideAnswer: without a solicited offer
	// there is no answer to take.
	ErrProvideAnswer = errors.New("camera: no solicited offer awaits an answer")
	// ErrTooManyStreams refuses a stream beyond MaxStreams; it travels with
	// RESOURCE_EXHAUSTED.
	ErrTooManyStreams = errors.New("camera: too many allocated streams")
	// ErrNotJPEG is a still whose content type is not image/jpeg.
	ErrNotJPEG = errors.New("camera: the still is not a JPEG")
	// ErrClosed is an offer to a host that was closed.
	ErrClosed = errors.New("camera: the host is closed")
	// ErrTooManyCandidates refuses a ProvideICECandidates call of more
	// than MaxPendingCandidates, one that would queue more than that
	// before Home Assistant named its session, or one beyond the
	// session's MaxSessionCandidates; it travels with RESOURCE_EXHAUSTED.
	ErrTooManyCandidates = errors.New("camera: too many ICE candidates")
	// ErrCandidateTooLong refuses a controller's ICE candidate over
	// MaxCandidateBytes; it travels with CONSTRAINT_ERROR.
	ErrCandidateTooLong = errors.New("camera: an ICE candidate over MaxCandidateBytes")
)

// MaxPendingCandidates bounds the controller's ICE candidates a session queues
// until Home Assistant names its session. Neither the command
// (ProvideICECandidates' list is "min 1" only, go-fabric
// cluster/spec/webrtctransportprovider/definition_gen.go:764 at v0.52.0) nor the
// kit (cluster/camera/provider.go:803-821 at v0.52.0) bounds them. An ICE agent
// gathers one host candidate per local address and one server reflexive or
// relayed candidate per STUN or TURN server and address — with bundling a few
// dozen at most — so 64 holds any real gathering while it bounds what a
// controller can park in a session it never sees answered. After Home
// Assistant's session event candidates pass through unqueued.
const MaxPendingCandidates = 64

// MaxSessionCandidates bounds the controller's ICE candidates of one
// session, queued or sent; MaxPendingCandidates also bounds one call
// after Home Assistant's session event. Each candidate is one
// camera/webrtc/candidate command, and the kit holds its command lock for
// the whole call, so an unbounded list would hold the camera's other
// commands. MaxPendingCandidates' reasoning — a few dozen per gathering —
// holds for the whole session; four gatherings' worth allows for ICE
// restarts.
const MaxSessionCandidates = 256

// MaxCandidateBytes bounds one ICE candidate, its line and its sdpMid
// together. A candidate line is a foundation, a component, a transport, a
// priority, an address, a port, a type and a few extensions (RFC 8839
// section 5.1) — a real one is under 300 bytes — and a media id is a short
// token. A longer one of Home Assistant's is refused and logged, the
// session stays; a controller's is refused with CONSTRAINT_ERROR. The
// bound is the host's own, not the specification's: ICECandidateStruct
// bounds the line not at all and SdpMid only below ("min 1", go-fabric
// cluster/spec/webrtctransportprovider/definition_gen.go:276-277, 301 at
// v0.52.0); CONSTRAINT_ERROR is the status of a field out of a server's
// range.
const MaxCandidateBytes = 1024

// MaxSessions bounds a camera's WebRTC sessions. Each is a session of
// Home Assistant's WebRTC provider (a go2rtc consumer, a peer connection)
// and a relay here. The bound is go-fabric's kit's
// (ProviderConfig.MaxSessions, cluster/camera/provider.go:68-87 at
// v0.52.0): go-hamapping's camera row passes it, with
// MaxSessionsPerFabric, from a host that implements its
// WebRTCSessionBounds (go-hamapping ports.go:57-118 at v0.21.0), as this
// one does ([Host.WebRTCSessionBounds]). A controller ecosystem opens one
// live view per viewer, and eight viewers of one camera is beyond any
// household.
const MaxSessions = 8

// MaxSessionsPerFabric is one fabric's bound, so one ecosystem cannot take
// every session of the camera. The kit holds it beside MaxSessions and
// evicts at both with what [Host.WebRTCSessionEviction] hands it (go-fabric
// cluster/camera/provider.go:88-136 at v0.52.0); eviction is on only with
// EvictIdle above zero beside a bound (cluster/camera/provider_cap.go:54-56
// at v0.52.0). At a bound a new offer takes, only at MaxSessions and with
// EvictAcrossFabrics, the longest-idle session of a fabric over its share
// for a fabric under its share, else the offering fabric's own longest-idle
// session; only one idle for EvictIdle; otherwise the kit refuses the offer
// before the port is asked (provider_cap.go:98-142, provider.go:720-730 at
// v0.52.0). A fabric's share is max(1, MaxSessions / n), at most
// MaxSessionsPerFabric, where n is the fabrics holding a session plus the
// offering one when it holds none (provider_cap.go:180-190 at v0.52.0):
// with 8 and 4 two fabrics never cross, and a third brings the table to 3,
// 3 and 2 (docs/guides/camera.md:513-515 at v0.52.0). Fabrics cross so that
// a new ecosystem gets its share of a full camera.
//
// The evicted session leaves CurrentSessions, the kit ends it through
// [Host.EndSession] with OutOfResources, which unsubscribes Home
// Assistant's session, and then sends its controller End with
// OutOfResources (provider_cap.go:245-260 at v0.52.0; the End's send as
// the comment at :236-245 states it). Idle is signalling-idle: the commit,
// an accepted re-offer, ProvideAnswer, an accepted ProvideICECandidates
// and the camera's Offer, Answer and IceCandidates are activity
// (provider.go:88-116, provider_peer.go:197-199 at v0.52.0); a view
// someone watches signals nothing, so a session beyond a share may be a
// watched view (provider.go:125-128 at v0.52.0). A SolicitOffer is
// admitted, and so evicts, before the port is asked (provider.go:615-630,
// the port's refusal :630-634 at v0.52.0); this host serves none
// ([Host.SolicitOffer]), so a solicit at a bound costs a view, and a spent
// claim holds for EvictIdle (provider_cap.go:148-175 at v0.52.0). An
// ecosystem sending SolicitOffer has not been observed.
const MaxSessionsPerFabric = MaxSessions / 2

// Defaults of [Options].
const (
	// DefaultEvictIdle is a minute: far beyond a session's signalling
	// phase, so a session being set up is never evicted.
	DefaultEvictIdle = time.Minute
	// StillReuse is how long a camera proxy still is handed to a further
	// snapshot of the same size instead of a new request.
	StillReuse = time.Second
)

// Stream is one camera/webrtc/offer subscription (*ha.Subscription).
type Stream interface {
	Events() <-chan json.RawMessage
	Err() error
	Unsubscribe(ctx context.Context) error
}

// Upstream is what the host asks of Home Assistant.
type Upstream interface {
	// Subscribe is camera/webrtc/offer.
	Subscribe(ctx context.Context, entityID, offer string) (Stream, error)
	// Candidate is camera/webrtc/candidate.
	Candidate(ctx context.Context, entityID, sessionID string, candidate ha.ICECandidate) error
	// Image is the camera proxy's still.
	Image(ctx context.Context, entityID string, width, height int) (data []byte, contentType string, err error)
}

// HA is the Upstream of a Home Assistant client.
func HA(c *ha.Client) Upstream { return client{c} }

type client struct{ c *ha.Client }

func (u client) Subscribe(ctx context.Context, entityID, offer string) (Stream, error) {
	return u.c.WebRTCOffer(ctx, entityID, offer)
}

func (u client) Candidate(ctx context.Context, entityID, sessionID string, candidate ha.ICECandidate) error {
	return u.c.WebRTCCandidate(ctx, entityID, sessionID, candidate)
}

func (u client) Image(ctx context.Context, entityID string, width, height int) (data []byte, contentType string, err error) {
	return u.c.Image(ctx, entityID, width, height)
}

// Signaller is the controller side of a session: *camera.Provider's
// signals (cluster/camera/provider_peer.go:102-189 at v0.52.0).
type Signaller interface {
	Answer(ctx context.Context, sessionID uint16, sdp string) error
	IceCandidates(ctx context.Context, sessionID uint16, candidates []wpdef.ICECandidateStruct) error
	End(ctx context.Context, sessionID uint16, reason wpdef.WebRTCEndReasonEnum) error
}

var _ Signaller = (*gfcamera.Provider)(nil)

// Options configure a [Host].
type Options struct {
	// Logger is the host's logger; nil is slog.Default().
	Logger *slog.Logger
	// Retries and RetryInterval bound the wait for a session the kit has
	// not stored yet — it stores the session after ProvideOffer returned
	// (cluster/camera/provider.go:743-750 at v0.52.0), and Home Assistant
	// may answer before — and for the signaller before [Host.Attach].
	// 0 is 10 and 50 ms.
	Retries       int
	RetryInterval time.Duration
	// SignalTimeout bounds one signal and one Home Assistant command; 0
	// is 10 s.
	SignalTimeout time.Duration
	// EvictIdle is the kit's eviction idle time,
	// [Host.WebRTCSessionEviction]'s first value: a session without
	// signalling for that long can make room for a new offer at
	// MaxSessions or MaxSessionsPerFabric ([MaxSessionsPerFabric]); 0 is
	// DefaultEvictIdle.
	EvictIdle time.Duration
}

// Host serves one camera entity's ports. Its methods are safe for
// concurrent use.
type Host struct {
	entity string
	up     Upstream
	opts   Options
	log    *slog.Logger

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	ready  chan struct{}

	mu  sync.Mutex
	sig Signaller
	// av is the attached device's stream management; nil before AttachDevice.
	av       *csdef.Server
	sessions map[uint16]*session
	closed   bool
	// still is the latest camera proxy request, shared by the snapshots
	// that arrive while it runs and reused for StillReuse.
	still *still

	// offers and stills are the runs of refused offers and snapshots.
	offers, stills failures
}

// session is one WebRTC session: the controller's id and Home Assistant's.
type session struct {
	id     uint16
	stream Stream
	// haID is Home Assistant's session id, from its session event;
	// pending holds the controller's candidates until it arrived, at most
	// MaxPendingCandidates.
	haID    string
	pending []ha.ICECandidate
	// sent counts the controller's candidates, queued or sent, against
	// MaxSessionCandidates.
	sent int
	// got counts Home Assistant's candidates against MaxSessionCandidates.
	got int
}

// still is one camera proxy request; its fields are set before done
// closes.
type still struct {
	w, h int
	done chan struct{}
	at   time.Time
	data []byte
	ct   string
	err  error
}

// dryHost stands in for a camera's host in a plan without a node: it has
// no upstream and is never attached, and New starts nothing.
var dryHost = New("", nil, Options{})

// DryPorts is go-hamapping's Options.Ports for a plan without a node
// (--dump-plan, the web UI's previews): a camera entity gets a host that
// serves nothing, every other entity none. go-hamapping decides a camera
// row on the ports' interfaces (go-hamapping plan.go:185-197 at v0.21.0),
// so the stand-in is a real *Host; the bridge's live hosts take its place
// when it builds.
func DryPorts(e model.Entity) any {
	if e.Platform() == "camera" {
		return dryHost
	}
	return nil
}

// New returns the host of an entity.
func New(entityID string, up Upstream, opts Options) *Host {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Retries <= 0 {
		opts.Retries = 10
	}
	if opts.RetryInterval <= 0 {
		opts.RetryInterval = 50 * time.Millisecond
	}
	if opts.SignalTimeout <= 0 {
		opts.SignalTimeout = 10 * time.Second
	}
	if opts.EvictIdle <= 0 {
		opts.EvictIdle = DefaultEvictIdle
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Host{
		entity: entityID, up: up, opts: opts,
		log: opts.Logger.With(slog.String("entity_id", entityID)),
		ctx: ctx, cancel: cancel, ready: make(chan struct{}),
		sessions: map[uint16]*session{},
	}
}

// Entity is the host's entity id.
func (h *Host) Entity() string { return h.entity }

// Attach sets the signaller, the *camera.Provider of the device the plan
// built. A different signaller — a rebuilt device — ends the sessions of
// the previous one with ReasonUnknown, through that one: the controller
// held them with that provider. They end beside the caller, which is the
// bridge's worker, on the host's context; Close waits for them.
//
//nolint:contextcheck // the ends outlive the sync that attaches
func (h *Host) Attach(s Signaller) {
	h.mu.Lock()
	prev := h.sig
	h.sig = s
	var stale []*session
	if prev != nil && prev != s {
		stale = h.takeAll()
	}
	if len(stale) > 0 {
		h.wg.Add(1)
	}
	select {
	case <-h.ready:
	default:
		close(h.ready)
	}
	h.mu.Unlock()
	if len(stale) == 0 {
		return
	}
	go func() {
		defer h.wg.Done()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(h.ctx), h.opts.SignalTimeout)
		defer cancel()
		h.endAll(ctx, prev, stale, "the camera's endpoint was replaced")
	}()
}

// takeAll takes every session out of the host. Called with mu held.
func (h *Host) takeAll() []*session {
	out := make([]*session, 0, len(h.sessions))
	for id, ss := range h.sessions {
		delete(h.sessions, id)
		out = append(out, ss)
	}
	return out
}

// endAll ends sessions the host holds no more, together: each one's
// unsubscribe and its End with ReasonUnknown through sig, which may be nil,
// go out at once. ctx bounds them all.
func (h *Host) endAll(ctx context.Context, sig Signaller, all []*session, cause string) {
	var ends sync.WaitGroup
	for _, ss := range all {
		h.ended(ss.id, ReasonUnknown, cause)
		ends.Go(func() {
			if err := ss.stream.Unsubscribe(ctx); err != nil {
				h.log.Debug("camera.unsubscribe", slog.Int("session", int(ss.id)), slog.String("error", err.Error()))
			}
		})
		ends.Go(func() { h.signalEnd(ctx, sig, ss.id, ReasonUnknown) })
	}
	ends.Wait()
}

// ended logs the end of a session, one line for each.
func (h *Host) ended(id uint16, reason wpdef.WebRTCEndReasonEnum, cause string) {
	h.log.Info("camera.session_ended", slog.Int("session", int(id)), slog.Int("reason", int(reason)), slog.String("cause", cause))
}

// ErrNoProvider is a device without the kit's *camera.Provider: one the
// camera row did not build on the host's ports.
var ErrNoProvider = errors.New("camera: the device has no WebRtcTransportProvider of the kit")

// AttachDevice attaches the *camera.Provider of the device the plan built
// on the host's ports — the server the node attaches its signalling route
// to (go-fabric node/webrtc_provider_peers.go:31-52 at v0.52.0) — through
// the typed server's Host, which is nil over a server not of the kit.
func (h *Host) AttachDevice(d *device.Device) error {
	srv, err := device.ServerOf[wpdef.Server](d)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNoProvider, err)
	}
	p := srv.Host()
	if p == nil {
		return fmt.Errorf("%w: %T", ErrNoProvider, srv.Underlying())
	}
	av, err := device.ServerOf[csdef.Server](d)
	if err != nil {
		return fmt.Errorf("camera: the device has no CameraAvStreamManagement: %w", err)
	}
	if err := av.OnWrite(refuseMute); err != nil {
		return fmt.Errorf("camera: MicrophoneMuted cannot be refused: %w", err)
	}
	h.mu.Lock()
	h.av = av
	h.mu.Unlock()
	h.Attach(p)
	return nil
}

// ErrMute refuses to mute the microphone; it travels with CONSTRAINT_ERROR.
var ErrMute = errors.New("camera: the microphone cannot be muted from here; Home Assistant's camera sends its sound as it is")

// refuseMute refuses a controller's MicrophoneMuted true. Home Assistant has
// no command that mutes a camera's microphone, and its provider agrees on the
// sound with the controller directly (camera/webrtc.py:252-303 at
// 2026.12.2): stored, the attribute would tell every controller that nobody
// hears the room while the sound goes on.
func refuseMute(_ context.Context, next csdef.State, attrID datatype.AttributeID) error {
	if attrID == csdef.AttrMicrophoneMuted && next.MicrophoneMuted {
		return contract.StatusError{Status: contract.StatusConstraintError, Message: ErrMute.Error()}
	}
	return nil
}

// Restored corrects what the node restored on the attached device when it
// took it in, after every batch: MicrophoneMuted true, which no controller
// can write, goes back to false, and a stream whose smallest value is above
// its largest goes, which two requests that did not overlap left behind.
func (h *Host) Restored(ctx context.Context) error {
	av := h.streamServer()
	if av == nil {
		return nil
	}
	st := av.Get(ctx)
	var err error
	if st.MicrophoneMuted {
		off := false
		err = av.Set(ctx, csdef.Patch{MicrophoneMuted: &off})
	}
	videos := slices.DeleteFunc(slices.Clone(st.AllocatedVideoStreams), impossibleVideo)
	snapshots := slices.DeleteFunc(slices.Clone(st.AllocatedSnapshotStreams), impossibleSnapshot)
	gone := len(st.AllocatedVideoStreams) - len(videos) + len(st.AllocatedSnapshotStreams) - len(snapshots)
	if gone == 0 {
		return err
	}
	// The allocated streams are the server's: no Set takes them, only the
	// restore that brought them (go-fabric cluster/camera/avstream.go:599-601,
	// 652-662 at v0.52.0).
	kit, ok := av.Underlying().(*gfcamera.AvStream)
	if !ok {
		return errors.Join(err, fmt.Errorf("camera: %T takes no streams back", av.Underlying()))
	}
	if rerr := kit.RestoreAttributes(ctx, csdef.Patch{AllocatedVideoStreams: &videos, AllocatedSnapshotStreams: &snapshots}); rerr != nil {
		return errors.Join(err, rerr)
	}
	h.log.Info("camera.streams_dropped", slog.Int("streams", gone), slog.String("hint", "no video or picture can meet them; the controller allocates a new one"))
	return err
}

func impossibleVideo(s csdef.VideoStreamStruct) bool {
	return s.MinFrameRate > s.MaxFrameRate || s.MinBitRate > s.MaxBitRate || impossible(s.MinResolution, s.MaxResolution)
}

func impossibleSnapshot(s csdef.SnapshotStreamStruct) bool {
	return impossible(s.MinResolution, s.MaxResolution)
}

func impossible(lo, hi csdef.VideoResolutionStruct) bool {
	return lo.Width > hi.Width || lo.Height > hi.Height
}

// Close ends every session with ReasonUnknown and stops the host. The
// sessions end together: each one's unsubscribe and End go out at once,
// also when ctx has ended (a daemon shutting down), and all of them are
// bounded by one deadline — SignalTimeout from now, or ctx's deadline when
// that is earlier. Close returns by that deadline; a signal still running
// then is abandoned, as is the host's other work (a relay's last signal, a
// still).
func (h *Host) Close(ctx context.Context) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	sig := h.sig
	all := h.takeAll()
	h.mu.Unlock()
	deadline := time.Now().Add(h.opts.SignalTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	ectx, cancel := context.WithDeadline(context.WithoutCancel(ctx), deadline)
	defer cancel()
	h.cancel()
	done := make(chan struct{})
	go func() {
		h.endAll(ectx, sig, all, "the camera left the bridge, or the daemon stops")
		h.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ectx.Done():
		select {
		case <-done:
			return
		default:
		}
		h.log.Warn("camera.close_overrun", slog.Int("sessions", len(all)), slog.String("error", ectx.Err().Error()))
	}
}

// SolicitOffer implements wpdef.ProviderPort: not served, since Home
// Assistant's API takes the client's offer only. The error carries
// INVALID_IN_STATE, which the kit's server passes through as the answer
// (cluster/camera/chime.go:271-279 at v0.52.0, specserver.CarriesStatus).
func (h *Host) SolicitOffer(context.Context, wpdef.OfferArgs) (wpdef.WebRTCSessionStruct, bool, error) {
	return wpdef.WebRTCSessionStruct{}, false, contract.StatusError{Status: contract.StatusInvalidInState, Message: ErrSolicitOffer.Error()}
}

// ProvideAnswer implements wpdef.ProviderPort: never expected.
func (h *Host) ProvideAnswer(context.Context, uint16, string) error { return ErrProvideAnswer }

// ProvideOffer implements wpdef.ProviderPort: the controller's offer goes
// to camera/webrtc/offer, and the session the kit stores is returned. A
// re-offer of a session the host holds replaces its Home Assistant
// session; when the new one fails, the session ends (the controller is
// told, which takes it out of CurrentSessions). The session bounds and
// their eviction are the kit's ([MaxSessionsPerFabric]): it admits the
// offer, and ends an evicted session through [Host.EndSession], before
// it asks this port.
//
// go-fabric runs one command of a camera's provider at a time
// (cluster/camera/provider.go:252-258 and cluster/camera/state.go:17-32
// at v0.52.0), so a slow Home Assistant holds the camera's other commands
// (EndSession, ProvideIceCandidates) until this offer returns (a replaced
// session's unsubscribe, within SignalTimeout, and the offer's call,
// within the request's deadline).
func (h *Host) ProvideOffer(ctx context.Context, args wpdef.OfferArgs) (wpdef.WebRTCSessionStruct, error) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return wpdef.WebRTCSessionStruct{}, ErrClosed
	}
	old := h.sessions[args.SessionID]
	delete(h.sessions, args.SessionID)
	h.mu.Unlock()
	if old != nil {
		h.unsubscribe(ctx, old)
	}
	stream, err := h.up.Subscribe(ctx, h.entity, args.Sdp)
	if err != nil {
		h.log.Log(ctx, h.offers.level(err), "camera.offer_failed", slog.Int("session", int(args.SessionID)), slog.String("error", err.Error()))
		if old != nil {
			// The kit keeps a session whose re-offer failed; its stream is
			// gone, so end it.
			h.ended(args.SessionID, ReasonICEFailed, "its new offer failed")
			h.tell(ctx, args.SessionID, ReasonICEFailed)
		}
		return wpdef.WebRTCSessionStruct{}, err
	}
	h.offers.level(nil)
	ss := &session{id: args.SessionID, stream: stream}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		h.unsubscribe(ctx, ss)
		return wpdef.WebRTCSessionStruct{}, ErrClosed
	}
	h.sessions[ss.id] = ss
	h.wg.Add(1)
	h.mu.Unlock()
	go h.relay(h.ctx, ss) //nolint:contextcheck // the relay outlives the controller's request; the host's context bounds it

	out := wpdef.WebRTCSessionStruct{
		Id: args.SessionID, PeerNodeId: args.PeerNodeID, PeerEndpointId: args.OriginatingEndpointID,
		StreamUsage: args.StreamUsage, VideoStreams: streams(args.VideoStreams, h.firstVideo(ctx)), AudioStreams: streams(args.AudioStreams, NominalStreamID),
		FabricIndex: args.FabricIndex,
	}
	if args.MetadataEnabled != nil {
		out.MetadataEnabled = *args.MetadataEnabled
	}
	h.log.Info("camera.session", slog.Int("session", int(ss.id)), slog.Uint64("peer_node", uint64(args.PeerNodeID)))
	return out, nil
}

// streams is the session's stream list: the first stream of the
// validated list, auto when the list is empty (the choice is the camera's),
// none when the offer named no stream of the kind.
func streams(l *[]uint16, auto uint16) *[]uint16 {
	if l == nil {
		return nil
	}
	if len(*l) > 0 {
		return &[]uint16{(*l)[0]}
	}
	return &[]uint16{auto}
}

// firstVideo is the video stream of a session whose offer leaves the choice
// to the camera: the first allocated one.
func (h *Host) firstVideo(ctx context.Context) uint16 {
	if av := h.streamServer(); av != nil {
		if all := av.Get(ctx).AllocatedVideoStreams; len(all) > 0 {
			return all[0].VideoStreamId
		}
	}
	return NominalStreamID
}

// streamServer is the attached device's stream management, nil before
// AttachDevice.
func (h *Host) streamServer() *csdef.Server {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.av
}

// ProvideIceCandidates implements wpdef.ProviderPort: each candidate goes
// to camera/webrtc/candidate with Home Assistant's session id; before
// Home Assistant named it, the candidates wait. A call carries at most
// MaxPendingCandidates, the queue holds at most as many, and a session
// takes at most MaxSessionCandidates; a call beyond is refused whole.
func (h *Host) ProvideIceCandidates(ctx context.Context, sessionID uint16, candidates []wpdef.ICECandidateStruct) error {
	h.mu.Lock()
	ss := h.sessions[sessionID]
	if ss == nil {
		h.mu.Unlock()
		return fmt.Errorf("%w: %d", gfcamera.ErrUnknownSession, sessionID)
	}
	refuse := func(what string, n int) error {
		return fmt.Errorf("%w: %s %d, %d more, session %d: %w", ErrTooManyCandidates, what, n, len(candidates), sessionID,
			contract.StatusError{Status: contract.StatusResourceExhausted, Message: ErrTooManyCandidates.Error()})
	}
	for _, c := range candidates {
		if n := len(c.Candidate) + len(c.SdpMid.Value); n > MaxCandidateBytes {
			h.mu.Unlock()
			return fmt.Errorf("%w: %d bytes, session %d: %w", ErrCandidateTooLong, n, sessionID,
				contract.StatusError{Status: contract.StatusConstraintError, Message: ErrCandidateTooLong.Error()})
		}
	}
	switch {
	case len(candidates) > MaxPendingCandidates:
		h.mu.Unlock()
		return refuse("call of at most", MaxPendingCandidates)
	case ss.sent+len(candidates) > MaxSessionCandidates:
		sent := ss.sent
		h.mu.Unlock()
		return refuse("session holds", sent)
	case ss.haID == "" && len(ss.pending)+len(candidates) > MaxPendingCandidates:
		queued := len(ss.pending)
		h.mu.Unlock()
		return refuse("queued", queued)
	}
	ss.sent += len(candidates)
	out := make([]ha.ICECandidate, len(candidates))
	for i, c := range candidates {
		out[i] = toHA(c)
	}
	haID := ss.haID
	if haID == "" {
		ss.pending = append(ss.pending, out...)
		h.mu.Unlock()
		return nil
	}
	h.mu.Unlock()
	for _, c := range out {
		if err := h.up.Candidate(ctx, h.entity, haID, c); err != nil {
			return err
		}
	}
	return nil
}

// EndSession implements wpdef.ProviderPort: Home Assistant's session is
// closed by unsubscribing the offer.
func (h *Host) EndSession(ctx context.Context, sessionID uint16, reason wpdef.WebRTCEndReasonEnum) error {
	h.mu.Lock()
	ss := h.sessions[sessionID]
	delete(h.sessions, sessionID)
	h.mu.Unlock()
	if ss != nil {
		h.ended(sessionID, reason, "by the controller, or by go-fabric at the bounds")
		h.unsubscribe(ctx, ss)
	}
	return nil
}

// WebRTCSessionBounds implements go-hamapping's WebRTCSessionBounds
// (ports.go:57-77 at v0.21.0): the camera row declares MaxSessions and
// MaxSessionsPerFabric as the kit's bounds.
func (h *Host) WebRTCSessionBounds() (total, perFabric int) {
	return MaxSessions, MaxSessionsPerFabric
}

// WebRTCSessionEviction implements go-hamapping's WebRTCSessionEviction
// (ports.go:79-97 at v0.21.0): the kit evicts at the bounds after
// Options.EvictIdle, across fabrics ([MaxSessionsPerFabric]).
func (h *Host) WebRTCSessionEviction() (idle time.Duration, acrossFabrics bool) {
	return h.opts.EvictIdle, true
}

var (
	_ hamapping.WebRTCSessionBounds   = (*Host)(nil)
	_ hamapping.WebRTCSessionEviction = (*Host)(nil)
)

// candidateBytes is what MaxCandidateBytes counts of a candidate: its
// line and its sdpMid.
func candidateBytes(line string, mid *string) int {
	if mid == nil {
		return len(line)
	}
	return len(line) + len(*mid)
}

func toHA(c wpdef.ICECandidateStruct) ha.ICECandidate {
	out := ha.ICECandidate{Candidate: c.Candidate}
	if !c.SdpMid.Null {
		mid := c.SdpMid.Value
		out.SdpMid = &mid
	}
	if !c.SdpmLineIndex.Null {
		idx := int(c.SdpmLineIndex.Value)
		out.SdpMLineIndex = &idx
	}
	return out
}

func fromHA(c ha.ICECandidate) (wpdef.ICECandidateStruct, bool) {
	var out wpdef.ICECandidateStruct
	out.Candidate = c.Candidate
	out.SdpMid.Null = c.SdpMid == nil || *c.SdpMid == ""
	if !out.SdpMid.Null {
		out.SdpMid.Value = *c.SdpMid
	}
	out.SdpmLineIndex.Null = c.SdpMLineIndex == nil
	if c.SdpMLineIndex != nil {
		if *c.SdpMLineIndex < 0 || *c.SdpMLineIndex > math.MaxUint16 {
			return out, false
		}
		out.SdpmLineIndex.Value = uint16(*c.SdpMLineIndex)
	}
	return out, true
}

// unsubscribe closes Home Assistant's session of ss, also when ctx ended:
// the session must not outlive the request that ends it.
func (h *Host) unsubscribe(ctx context.Context, ss *session) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), h.opts.SignalTimeout)
	defer cancel()
	if err := ss.stream.Unsubscribe(ctx); err != nil {
		h.log.Debug("camera.unsubscribe", slog.Int("session", int(ss.id)), slog.String("error", err.Error()))
	}
}

// own reports whether ss is still the host's session of its id.
func (h *Host) own(ss *session) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sessions[ss.id] == ss
}

// relay carries one session's Home Assistant events to the controller,
// in their order.
func (h *Host) relay(ctx context.Context, ss *session) {
	defer h.wg.Done()
	for raw := range ss.stream.Events() {
		var ev ha.WebRTCEvent
		if err := json.Unmarshal(raw, &ev); err != nil {
			h.log.Warn("camera.event_refused", slog.Int("session", int(ss.id)), slog.String("error", err.Error()))
			continue
		}
		if !h.event(ctx, ss, ev) {
			return
		}
	}
	// The subscription ended: unsubscribed by the host, or the
	// connection dropped (Err set) — then the session went with it.
	if err := ss.stream.Err(); err != nil && h.own(ss) {
		h.end(ctx, ss, ReasonUnknown, "Home Assistant's side is gone: "+err.Error())
	}
}

// event handles one event; false ends the relay. The host signals the
// controller only for an event it acts on, and the kit counts the camera's
// signals as the session's activity (go-fabric
// cluster/camera/provider_peer.go:197-199 at v0.52.0), so an event it
// ignores or refuses does not keep the session from the eviction at the
// bounds.
func (h *Host) event(ctx context.Context, ss *session, ev ha.WebRTCEvent) bool {
	switch ev.Type {
	case ha.WebRTCSession:
		h.mu.Lock()
		ss.haID = ev.SessionID
		pending := ss.pending
		ss.pending = nil
		h.mu.Unlock()
		for _, c := range pending {
			cctx, cancel := context.WithTimeout(ctx, h.opts.SignalTimeout)
			err := h.up.Candidate(cctx, h.entity, ev.SessionID, c)
			cancel()
			if err != nil {
				h.log.Warn("camera.candidate_failed", slog.Int("session", int(ss.id)), slog.String("error", err.Error()))
			}
		}
	case ha.WebRTCAnswer:
		if ev.Answer == "" {
			// No SDP to relay: the session cannot stand, as after Home
			// Assistant's error.
			h.log.Warn("camera.answer_empty", slog.Int("session", int(ss.id)))
			h.end(ctx, ss, ReasonICEFailed, "an answer without an SDP")
			return false
		}
		return h.signal(ctx, ss, "Answer", func(ctx context.Context, s Signaller) error { return s.Answer(ctx, ss.id, ev.Answer) })
	case ha.WebRTCCandidate:
		if ev.Candidate == nil || ev.Candidate.Candidate == "" {
			// The end-of-candidates indication (webrtc_models/__init__.py:
			// 89-92 at 0.3.0) has no counterpart in ICECandidates.
			return true
		}
		// Home Assistant's side is held to the controller's bound:
		// MaxSessionCandidates per session, refused or relayed, and
		// MaxCandidateBytes per candidate.
		h.mu.Lock()
		ss.got++
		got := ss.got
		h.mu.Unlock()
		if got > MaxSessionCandidates {
			h.log.Warn("camera.candidates_exceeded", slog.Int("session", int(ss.id)), slog.Int("max", MaxSessionCandidates))
			h.end(ctx, ss, ReasonICEFailed, "too many candidates of Home Assistant")
			return false
		}
		if n := candidateBytes(ev.Candidate.Candidate, ev.Candidate.SdpMid); n > MaxCandidateBytes {
			h.log.Warn("camera.candidate_refused", slog.Int("session", int(ss.id)), slog.Int("bytes", n), slog.Int("max", MaxCandidateBytes))
			return true
		}
		c, ok := fromHA(*ev.Candidate)
		if !ok {
			h.log.Warn("camera.candidate_refused", slog.Int("session", int(ss.id)), slog.Int("sdp_mline_index", *ev.Candidate.SdpMLineIndex))
			return true
		}
		return h.signal(ctx, ss, "IceCandidates", func(ctx context.Context, s Signaller) error {
			return s.IceCandidates(ctx, ss.id, []wpdef.ICECandidateStruct{c})
		})
	case ha.WebRTCError:
		h.log.Warn("camera.ha_error", slog.Int("session", int(ss.id)), slog.String("code", ha.Excerpt(ev.Code)), slog.String("message", ha.Excerpt(ev.Message)))
		h.end(ctx, ss, ReasonICEFailed, "Home Assistant reported an error")
		return false
	default:
		h.log.Debug("camera.event_ignored", slog.Int("session", int(ss.id)), slog.String("type", ev.Type))
	}
	return true
}

// signaller waits for Attach up to the retry bound.
func (h *Host) signaller(ctx context.Context) Signaller {
	t := time.NewTimer(time.Duration(h.opts.Retries) * h.opts.RetryInterval)
	defer t.Stop()
	select {
	case <-h.ready:
	case <-t.C:
	case <-ctx.Done():
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sig
}

// signal sends one signal, retrying while the kit does not hold the
// session yet; a failure is logged once and ends the session. false ends
// the relay.
func (h *Host) signal(ctx context.Context, ss *session, command string, fn func(context.Context, Signaller) error) bool {
	s := h.signaller(ctx)
	if s == nil {
		h.log.Error("camera.signal_failed", slog.Int("session", int(ss.id)), slog.String("command", command), slog.String("error", "no WebRtcTransportProvider attached"))
		h.drop(ctx, ss, ReasonICEFailed, "no provider attached")
		return false
	}
	var err error
	for attempt := 0; ; attempt++ {
		if !h.own(ss) {
			return false
		}
		sctx, cancel := context.WithTimeout(ctx, h.opts.SignalTimeout)
		err = fn(sctx, s)
		cancel()
		if err == nil {
			return true
		}
		if !errors.Is(err, gfcamera.ErrUnknownSession) || attempt+1 >= h.opts.Retries {
			break
		}
		select {
		case <-time.After(h.opts.RetryInterval):
		case <-ctx.Done():
			return false
		}
	}
	if errors.Is(err, gfcamera.ErrPayloadTooLarge) {
		h.log.Error("camera.signal_too_large", slog.Int("session", int(ss.id)), slog.String("command", command), slog.String("error", err.Error()),
			slog.String("hint", "the controller reached the bridge over UDP; a signal carrying an SDP needs the controller's TCP session"))
	} else {
		h.log.Warn("camera.signal_failed", slog.Int("session", int(ss.id)), slog.String("command", command), slog.String("error", err.Error()))
	}
	h.end(ctx, ss, ReasonICEFailed, "a signal did not reach the controller")
	return false
}

// end drops the session and tells the controller.
func (h *Host) end(ctx context.Context, ss *session, reason wpdef.WebRTCEndReasonEnum, cause string) {
	if !h.drop(ctx, ss, reason, cause) {
		return
	}
	h.tell(ctx, ss.id, reason)
}

// tell sends the controller End for the session of id, also when ctx has
// ended, bounded by SignalTimeout.
func (h *Host) tell(ctx context.Context, id uint16, reason wpdef.WebRTCEndReasonEnum) {
	h.mu.Lock()
	s := h.sig
	h.mu.Unlock()
	ectx, cancel := context.WithTimeout(context.WithoutCancel(ctx), h.opts.SignalTimeout)
	defer cancel()
	h.signalEnd(ectx, s, id, reason)
}

// signalEnd sends End through s, which may be nil; the kit takes the
// session out of CurrentSessions whether or not the command arrives. A
// session can end before the kit stored it ([Options].Retries), so End is
// tried again as the other signals are, unless the id went to a session of a
// new offer meanwhile.
func (h *Host) signalEnd(ctx context.Context, s Signaller, id uint16, reason wpdef.WebRTCEndReasonEnum) {
	if s == nil {
		return
	}
	for attempt := 1; ; attempt++ {
		err := s.End(ctx, id, reason)
		if err == nil {
			return
		}
		if !errors.Is(err, gfcamera.ErrUnknownSession) || attempt >= h.opts.Retries {
			h.log.Debug("camera.end", slog.Int("session", int(id)), slog.String("error", err.Error()))
			return
		}
		select {
		case <-time.After(h.opts.RetryInterval):
		case <-ctx.Done():
			return
		}
		h.mu.Lock()
		again := h.sessions[id] != nil
		h.mu.Unlock()
		if again {
			return
		}
	}
}

// drop removes the session and closes Home Assistant's; false when it
// was gone already.
func (h *Host) drop(ctx context.Context, ss *session, reason wpdef.WebRTCEndReasonEnum, cause string) bool {
	h.mu.Lock()
	ours := h.sessions[ss.id] == ss
	if ours {
		delete(h.sessions, ss.id)
	}
	h.mu.Unlock()
	if ours {
		h.ended(ss.id, reason, cause)
		h.unsubscribe(ctx, ss)
	}
	return ours
}

// failures keeps a controller that asks again and again from filling the
// log: the first failure of a run and each one with another reason is a
// warning, the same one again a Debug line.
type failures struct {
	mu   sync.Mutex
	last string
}

// level is the level to log err at; nil, a success, ends the run.
func (f *failures) level(err error) slog.Level {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err == nil {
		f.last = ""
		return slog.LevelDebug
	}
	if f.last == err.Error() {
		return slog.LevelDebug
	}
	f.last = err.Error()
	return slog.LevelWarn
}

// VideoStreamAllocate implements csdef.VideoStreamPort: an allocated stream
// that covers the request, which the server narrows to it, else one of its
// own.
func (h *Host) VideoStreamAllocate(ctx context.Context, args csdef.VideoStreamStruct) (uint16, error) {
	av := h.streamServer()
	if av == nil {
		return NominalStreamID, nil
	}
	if kit := av.Host(); kit != nil {
		if id, ok := kit.ReusableVideoStreamID(args); ok {
			return id, nil
		}
	}
	all := av.Get(ctx).AllocatedVideoStreams
	return freeStream(func(id uint16) bool {
		return slices.ContainsFunc(all, func(s csdef.VideoStreamStruct) bool { return s.VideoStreamId == id })
	})
}

// freeStream is the lowest stream id that is not taken, within MaxStreams.
func freeStream(taken func(id uint16) bool) (uint16, error) {
	for id := NominalStreamID; id < NominalStreamID+MaxStreams; id++ {
		if !taken(id) {
			return id, nil
		}
	}
	return 0, fmt.Errorf("%w: at most %d: %w", ErrTooManyStreams, MaxStreams,
		contract.StatusError{Status: contract.StatusResourceExhausted, Message: ErrTooManyStreams.Error()})
}

// VideoStreamAllocated implements csdef.VideoStreamPort: nothing to start.
func (h *Host) VideoStreamAllocated(context.Context, csdef.VideoStreamStruct, csdef.StreamAllocationAction) {
}

// VideoStreamModify implements csdef.VideoStreamPort: the server knows the
// stream, and a nominal one has nothing to change. So it is for the ports'
// other Modify and Deallocate.
func (h *Host) VideoStreamModify(context.Context, uint16, *bool, *bool) error { return nil }

// VideoStreamDeallocate implements csdef.VideoStreamPort.
func (h *Host) VideoStreamDeallocate(context.Context, uint16) error { return nil }

// AudioStreamAllocate implements csdef.AudioStreamPort: the one nominal
// stream, which the server leaves as it was first allocated.
func (h *Host) AudioStreamAllocate(context.Context, csdef.AudioStreamStruct) (uint16, error) {
	return NominalStreamID, nil
}

// AudioStreamDeallocate implements csdef.AudioStreamPort.
func (h *Host) AudioStreamDeallocate(context.Context, uint16) error { return nil }

// SnapshotStreamAllocate implements csdef.SnapshotStreamPort, as
// VideoStreamAllocate.
func (h *Host) SnapshotStreamAllocate(ctx context.Context, args csdef.SnapshotStreamStruct) (uint16, error) {
	av := h.streamServer()
	if av == nil {
		return NominalStreamID, nil
	}
	if kit := av.Host(); kit != nil {
		if id, ok := kit.ReusableSnapshotStreamID(args); ok {
			return id, nil
		}
	}
	all := av.Get(ctx).AllocatedSnapshotStreams
	return freeStream(func(id uint16) bool {
		return slices.ContainsFunc(all, func(s csdef.SnapshotStreamStruct) bool { return s.SnapshotStreamId == id })
	})
}

// SnapshotStreamModify implements csdef.SnapshotStreamPort.
func (h *Host) SnapshotStreamModify(context.Context, uint16, *bool, *bool) error { return nil }

// SnapshotStreamDeallocate implements csdef.SnapshotStreamPort.
func (h *Host) SnapshotStreamDeallocate(context.Context, uint16) error { return nil }

// CaptureSnapshot implements csdef.SnapshotCapturePort: Home Assistant's
// camera proxy still at the requested resolution, which Home Assistant
// scales down only; the response names the size the JPEG has. One request
// runs per camera at a time; a snapshot of the size it asks shares its
// result, and a still younger than StillReuse is reused.
func (h *Host) CaptureSnapshot(ctx context.Context, _ *uint16, res csdef.VideoResolutionStruct) (csdef.CaptureSnapshotResponse, error) {
	out, err := h.snapshot(ctx, res)
	if level := h.stills.level(err); err != nil {
		h.log.Log(ctx, level, "camera.snapshot_failed", slog.String("error", err.Error()))
	}
	return out, err
}

func (h *Host) snapshot(ctx context.Context, res csdef.VideoResolutionStruct) (csdef.CaptureSnapshotResponse, error) {
	data, ct, err := h.image(ctx, int(res.Width), int(res.Height))
	if err != nil {
		return csdef.CaptureSnapshotResponse{}, err
	}
	if ct != "image/jpeg" {
		return csdef.CaptureSnapshotResponse{}, fmt.Errorf("%w: %q", ErrNotJPEG, ct)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "jpeg" {
		return csdef.CaptureSnapshotResponse{}, fmt.Errorf("%w: %w", ErrNotJPEG, err)
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > math.MaxUint16 || cfg.Height > math.MaxUint16 {
		return csdef.CaptureSnapshotResponse{}, fmt.Errorf("camera: a still of %dx%d", cfg.Width, cfg.Height)
	}
	return csdef.CaptureSnapshotResponse{
		Data: data, ImageCodec: csdef.ImageCodecJpeg,
		Resolution: csdef.VideoResolutionStruct{Width: uint16(cfg.Width), Height: uint16(cfg.Height)},
	}, nil
}

// image is the camera proxy's still of w×ht through the host's one
// request (Host.still). The request runs on the host's context, bounded
// by the upstream's own timeout, so a caller that gives up does not fail
// the others; each caller waits on its own ctx.
func (h *Host) image(ctx context.Context, w, ht int) (data []byte, contentType string, err error) {
	for {
		h.mu.Lock()
		st := h.still
		if st != nil {
			select {
			case <-st.done:
				if st.w == w && st.h == ht && st.err == nil && time.Since(st.at) < StillReuse {
					h.mu.Unlock()
					return st.data, st.ct, nil
				}
			default:
				h.mu.Unlock()
				select {
				case <-st.done:
				case <-ctx.Done():
					return nil, "", ctx.Err()
				}
				if st.w == w && st.h == ht {
					return st.data, st.ct, st.err
				}
				continue
			}
		}
		if h.closed {
			h.mu.Unlock()
			return nil, "", ErrClosed
		}
		st = &still{w: w, h: ht, done: make(chan struct{})}
		h.still = st
		h.wg.Add(1)
		h.mu.Unlock()
		go func() {
			defer h.wg.Done()
			st.data, st.ct, st.err = h.up.Image(h.ctx, h.entity, w, ht) //nolint:contextcheck // shared by every waiting snapshot; the host bounds it
			st.at = time.Now()
			close(st.done)
		}()
	}
}

// The host serves every port of the camera row.
var (
	_ wpdef.ProviderPort        = (*Host)(nil)
	_ csdef.VideoStreamPort     = (*Host)(nil)
	_ csdef.AudioStreamPort     = (*Host)(nil)
	_ csdef.SnapshotStreamPort  = (*Host)(nil)
	_ csdef.SnapshotCapturePort = (*Host)(nil)
)
