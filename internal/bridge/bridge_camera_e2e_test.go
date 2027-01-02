// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors. Portions derived from Home Assistant Core, Copyright The Home Assistant Authors, Apache-2.0.

package bridge_test

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"log/slog"
	"slices"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/cluster/spec"
	csdef "thingfabric.dev/go-fabric/cluster/spec/cameraavstreammanagement"
	wpdef "thingfabric.dev/go-fabric/cluster/spec/webrtctransportprovider"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/controller/client"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"
	"thingfabric.dev/go-fabric/fabrictest"

	"thingfabric.dev/go-ha2fabric/internal/bridge"
	"thingfabric.dev/go-ha2fabric/internal/camera"
	"thingfabric.dev/go-ha2fabric/internal/expose"
	"thingfabric.dev/go-ha2fabric/internal/ha/hatest"
	"thingfabric.dev/go-ha2fabric/internal/plan"
)

const cameraDeviceType = 0x0142 // go-fabric device/camera_gen.go:22-23 at v0.52.0

func (e *env) verdict(entityID string) plan.Verdict {
	e.t.Helper()
	vs := e.br.Plan()
	for i := range vs {
		if vs[i].EntityID == entityID {
			return vs[i]
		}
	}
	e.t.Fatalf("no verdict for %s", entityID)
	return plan.Verdict{}
}

func (e *env) sessions(ep datatype.EndpointNumber) []wpdef.WebRTCSessionStruct {
	e.t.Helper()
	vals, err := fabrictest.ReadCluster(e.ctx, e.pair, ep, wpdef.ClusterID)
	if err != nil {
		e.t.Fatal(err)
	}
	st, _ := wpdef.StateFrom(vals)
	return st.CurrentSessions
}

// TestCameraEndToEnd drives a camera through a commissioned controller:
// the Camera endpoint, a stream allocation, ProvideOffer to
// camera/webrtc/offer, the controller's candidates to
// camera/webrtc/candidate with Home Assistant's session id, EndSession to
// unsubscribe_events, and CaptureSnapshot from the camera proxy. The
// controller of fabrictest has no WebRtcTransportRequestor, so the
// camera's Answer and IceCandidates reaching a requestor are held by
// internal/camera's tests and by go-fabric's
// node/webrtc_provider_peers_test.go at v0.52.0; here a scripted answer shows the
// signal goes out and, refused, ends the session.
func TestCameraEndToEnd(t *testing.T) {
	e := newEnv(t, expose.Rule{Assist: true}, func(o *setup) { o.camera = true })
	e.commission()
	cam := e.mustEndpoint("camera.front_door")
	if v := e.verdict("camera.front_door"); v.DeviceType != cameraDeviceType || v.Row != "camera/camera" {
		t.Fatalf("camera verdict %+v", v)
	}
	if v := e.verdict("camera.doorbell_still"); v.Endpoint != 0 || v.State != "unmappable" {
		t.Fatalf("a camera without STREAM %+v", v)
	}

	invoke := func(req spec.RequestPayload) client.Result {
		t.Helper()
		res, err := fabrictest.Invoke(e.ctx, e.pair, cam, req)
		if err != nil {
			cluster, cmd := req.RequestCommand()
			t.Fatalf("command 0x%02x of cluster 0x%04x: %v", cmd, cluster, err)
		}
		return res
	}
	res := invoke(csdef.VideoStreamAllocateRequest{
		StreamUsage: csdef.StreamUsageLiveView, VideoCodec: csdef.VideoCodecH264, MinFrameRate: 15, MaxFrameRate: 30,
		MinResolution: csdef.VideoResolutionStruct{Width: 640, Height: 480}, MaxResolution: csdef.VideoResolutionStruct{Width: 1920, Height: 1080},
		MinBitRate: 10000, MaxBitRate: 2000000, KeyFrameInterval: 4000,
	})
	var video csdef.VideoStreamAllocateResponse
	if err := video.DecodeTLV(res.Fields); err != nil || video.VideoStreamId != 1 {
		t.Fatalf("VideoStreamAllocate %+v %v", video, err)
	}

	e.ha.SetWebRTCScript(func(o hatest.Offer) []map[string]any { return []map[string]any{hatest.SessionEvent(o.SessionID)} })
	usage := wpdef.StreamUsageLiveView
	origin := datatype.EndpointNumber(1)
	offer := "v=0\r\no=- 1 1 IN IP4 192.0.2.1\r\ns=controller\r\n"
	res = invoke(wpdef.ProvideOfferRequest{
		WebRtcSessionId: spec.NullOf[uint16](), Sdp: offer, StreamUsage: &usage, OriginatingEndpointId: &origin,
		VideoStreams: &[]uint16{video.VideoStreamId},
	})
	var po wpdef.ProvideOfferResponse
	if err := po.DecodeTLV(res.Fields); err != nil {
		t.Fatal(err)
	}
	if o := e.ha.Offers(); len(o) != 1 || o[0].EntityID != "camera.front_door" || o[0].SDP != offer {
		t.Fatalf("offers %+v", o)
	}
	if s := e.sessions(cam); len(s) != 1 || s[0].Id != po.WebRtcSessionId || s[0].PeerEndpointId != origin {
		t.Fatalf("CurrentSessions %+v", s)
	}

	res = invoke(wpdef.ProvideIceCandidatesRequest{
		WebRtcSessionId: po.WebRtcSessionId,
		IceCandidates:   []wpdef.ICECandidateStruct{{Candidate: "candidate:9 1 UDP 1 192.0.2.1 5000 typ host", SdpMid: spec.ValueOf("0"), SdpmLineIndex: spec.ValueOf[uint16](0)}},
	})
	_ = res
	if err := e.ha.Await(e.ctx, "the controller's candidate", func() bool { return len(e.ha.Candidates()) == 1 }); err != nil {
		t.Fatal(err)
	}
	if c := e.ha.Candidates()[0]; c.SessionID != e.ha.Offers()[0].SessionID || c.Candidate["candidate"] != "candidate:9 1 UDP 1 192.0.2.1 5000 typ host" || c.Candidate["sdpMid"] != "0" {
		t.Fatalf("candidate %+v", c)
	}

	invoke(wpdef.EndSessionRequest{WebRtcSessionId: po.WebRtcSessionId, Reason: 2})
	if u := e.ha.Unsubscribed(); len(u) != 1 || u[0] != e.ha.Offers()[0].ID {
		t.Fatalf("unsubscribed %v", u)
	}
	if s := e.sessions(cam); len(s) != 0 {
		t.Fatalf("CurrentSessions after EndSession %+v", s)
	}

	// Home Assistant's answer goes to the controller, whose node serves no
	// requestor: the refused signal ends the session.
	e.ha.SetWebRTCScript(nil)
	res = invoke(wpdef.ProvideOfferRequest{
		WebRtcSessionId: spec.NullOf[uint16](), Sdp: offer, StreamUsage: &usage, OriginatingEndpointId: &origin,
		VideoStreams: &[]uint16{video.VideoStreamId},
	})
	if err := po.DecodeTLV(res.Fields); err != nil {
		t.Fatal(err)
	}
	e.eventually("the refused answer ends the session", func() bool {
		return len(e.sessions(cam)) == 0 && len(e.ha.Unsubscribed()) == 2
	})

	res = invoke(csdef.SnapshotStreamAllocateRequest{
		ImageCodec: csdef.ImageCodecJpeg, MaxFrameRate: 30, Quality: 90,
		MinResolution: csdef.VideoResolutionStruct{Width: 320, Height: 240}, MaxResolution: csdef.VideoResolutionStruct{Width: 1920, Height: 1080},
	})
	var snap csdef.SnapshotStreamAllocateResponse
	if err := snap.DecodeTLV(res.Fields); err != nil || snap.SnapshotStreamId != 1 {
		t.Fatalf("SnapshotStreamAllocate %+v %v", snap, err)
	}
	var jp bytes.Buffer
	if err := jpeg.Encode(&jp, image.NewGray(image.Rect(0, 0, 160, 120)), nil); err != nil {
		t.Fatal(err)
	}
	e.ha.SetImage("camera.front_door", jp.Bytes())
	res = invoke(csdef.CaptureSnapshotRequest{
		SnapshotStreamId: spec.ValueOf(snap.SnapshotStreamId), RequestedResolution: csdef.VideoResolutionStruct{Width: 640, Height: 480},
	})
	var shot csdef.CaptureSnapshotResponse
	if err := shot.DecodeTLV(res.Fields); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(shot.Data, jp.Bytes()) || shot.ImageCodec != csdef.ImageCodecJpeg || shot.Resolution.Width != 160 || shot.Resolution.Height != 120 {
		t.Fatalf("snapshot %d bytes %v %+v", len(shot.Data), shot.ImageCodec, shot.Resolution)
	}
	if r := e.ha.ImageRequests(); len(r) != 1 || r[0].Width != "640" || r[0].Height != "480" {
		t.Fatalf("camera proxy requests %+v", r)
	}
}

// TestCameraOffEndToEnd: with the option off (the default) no camera
// endpoint exists, and the verdict says why.
func TestCameraOffEndToEnd(t *testing.T) {
	e := newEnv(t, expose.Rule{Assist: true})
	for _, id := range []string{"camera.front_door", "camera.doorbell_still"} {
		if v := e.verdict(id); v.Endpoint != 0 || v.State != "unmappable" || v.Row != "" {
			t.Fatalf("%s with the camera off %+v", id, v)
		}
	}
}

// TestCameraOfferRefusedEndToEnd: an offer Home Assistant refuses — here a
// camera without WebRTC, webrtc_offer_failed as Home Assistant core
// answers it (homeassistant/components/camera/webrtc.py:213-248, 260 at
// 2026.12.2) — goes ha.Client → camera.HA → camera.Host and reaches the
// controller as the command's failure; no session is held.
func TestCameraOfferRefusedEndToEnd(t *testing.T) {
	e := newEnv(t, expose.Rule{Assist: true}, func(o *setup) { o.camera = true })
	e.commission()
	cam := e.mustEndpoint("camera.front_door")
	res, err := fabrictest.Invoke(e.ctx, e.pair, cam, csdef.VideoStreamAllocateRequest{
		StreamUsage: csdef.StreamUsageLiveView, VideoCodec: csdef.VideoCodecH264, MinFrameRate: 15, MaxFrameRate: 30,
		MinResolution: csdef.VideoResolutionStruct{Width: 640, Height: 480}, MaxResolution: csdef.VideoResolutionStruct{Width: 1920, Height: 1080},
		MinBitRate: 10000, MaxBitRate: 2000000, KeyFrameInterval: 4000,
	})
	var video csdef.VideoStreamAllocateResponse
	if err != nil || video.DecodeTLV(res.Fields) != nil {
		t.Fatalf("VideoStreamAllocate: %v", err)
	}
	e.ha.SetWebRTC("camera.front_door", false)
	usage, origin := wpdef.StreamUsageLiveView, datatype.EndpointNumber(1)
	_, err = fabrictest.Invoke(e.ctx, e.pair, cam, wpdef.ProvideOfferRequest{
		WebRtcSessionId: spec.NullOf[uint16](), Sdp: "v=0\r\no=- 1 1 IN IP4 192.0.2.1\r\ns=controller\r\n", StreamUsage: &usage, OriginatingEndpointId: &origin,
		VideoStreams: &[]uint16{video.VideoStreamId},
	})
	var se *client.StatusError
	if !errors.As(err, &se) {
		t.Fatalf("a refused offer answered %v, want a status", err)
	}
	if s := e.sessions(cam); len(s) != 0 {
		t.Fatalf("CurrentSessions after a refused offer %+v", s)
	}
	if o := e.ha.Offers(); len(o) != 0 {
		t.Fatalf("the refused offer was taken: %+v", o)
	}
}

// cameraSession opens a live view of the camera on ep through the
// controller: a video stream, then ProvideOffer; Home Assistant names its
// session and answers nothing, so the view stands without signalling.
// It returns the session's id and the command's error.
func (e *env) cameraSession(ep datatype.EndpointNumber, video uint16) (uint16, error) {
	e.t.Helper()
	usage, origin := wpdef.StreamUsageLiveView, datatype.EndpointNumber(1)
	res, err := fabrictest.Invoke(e.ctx, e.pair, ep, wpdef.ProvideOfferRequest{
		WebRtcSessionId: spec.NullOf[uint16](), Sdp: "v=0\r\no=- 1 1 IN IP4 192.0.2.1\r\ns=controller\r\n", StreamUsage: &usage, OriginatingEndpointId: &origin,
		VideoStreams: &[]uint16{video},
	})
	if err != nil {
		return 0, err
	}
	var po wpdef.ProvideOfferResponse
	if err := po.DecodeTLV(res.Fields); err != nil {
		e.t.Fatal(err)
	}
	return po.WebRtcSessionId, nil
}

// cameraVideo allocates the camera's live view stream on ep.
func (e *env) cameraVideo(ep datatype.EndpointNumber) uint16 {
	e.t.Helper()
	res, err := fabrictest.Invoke(e.ctx, e.pair, ep, csdef.VideoStreamAllocateRequest{
		StreamUsage: csdef.StreamUsageLiveView, VideoCodec: csdef.VideoCodecH264, MinFrameRate: 15, MaxFrameRate: 30,
		MinResolution: csdef.VideoResolutionStruct{Width: 640, Height: 480}, MaxResolution: csdef.VideoResolutionStruct{Width: 1920, Height: 1080},
		MinBitRate: 10000, MaxBitRate: 2000000, KeyFrameInterval: 4000,
	})
	var video csdef.VideoStreamAllocateResponse
	if err != nil || video.DecodeTLV(res.Fields) != nil {
		e.t.Fatalf("VideoStreamAllocate: %v", err)
	}
	return video.VideoStreamId
}

// TestCameraFabricBoundEndToEnd (#83): the kit holds the bounds the host
// declares. One controller fills its fabric's MaxSessionsPerFabric; its
// next offer, with no session idle for EvictIdle (a minute), is refused
// with RESOURCE_EXHAUSTED before Home Assistant is asked.
func TestCameraFabricBoundEndToEnd(t *testing.T) {
	e := newEnv(t, expose.Rule{Assist: true}, func(o *setup) { o.camera = true })
	e.commission()
	cam := e.mustEndpoint("camera.front_door")
	video := e.cameraVideo(cam)
	e.ha.SetWebRTCScript(func(o hatest.Offer) []map[string]any { return []map[string]any{hatest.SessionEvent(o.SessionID)} })
	for range camera.MaxSessionsPerFabric {
		if _, err := e.cameraSession(cam, video); err != nil {
			t.Fatal(err)
		}
	}
	_, err := e.cameraSession(cam, video)
	var se *client.StatusError
	if !errors.As(err, &se) || se.Status != contract.StatusResourceExhausted {
		t.Fatalf("an offer beyond the fabric's bound answered %v, want RESOURCE_EXHAUSTED", err)
	}
	if o := e.ha.Offers(); len(o) != camera.MaxSessionsPerFabric {
		t.Fatalf("Home Assistant saw %d offers", len(o))
	}
	if s := e.sessions(cam); len(s) != camera.MaxSessionsPerFabric {
		t.Fatalf("CurrentSessions %d", len(s))
	}
}

// TestCameraEvictionEndToEnd (#83): with a short EvictIdle, an offer at
// the fabric's bound ends the fabric's session idle longest — Home
// Assistant's session is closed — and is served in its place.
func TestCameraEvictionEndToEnd(t *testing.T) {
	const idle = 300 * time.Millisecond
	e := newEnv(t, expose.Rule{Assist: true}, func(o *setup) {
		o.camera = true
		bridge.SetCameraEvictIdle(&o.Options, idle)
	})
	e.commission()
	cam := e.mustEndpoint("camera.front_door")
	video := e.cameraVideo(cam)
	e.ha.SetWebRTCScript(func(o hatest.Offer) []map[string]any { return []map[string]any{hatest.SessionEvent(o.SessionID)} })
	ids := make([]uint16, 0, camera.MaxSessionsPerFabric)
	for range camera.MaxSessionsPerFabric {
		id, err := e.cameraSession(cam, video)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	time.Sleep(2 * idle)
	id, err := e.cameraSession(cam, video)
	if err != nil {
		t.Fatalf("an offer at the bound with idle sessions: %v", err)
	}
	if o := e.ha.Offers(); len(o) != camera.MaxSessionsPerFabric+1 {
		t.Fatalf("Home Assistant saw %d offers", len(o))
	}
	e.eventually("the evicted session's unsubscribe", func() bool { return len(e.ha.Unsubscribed()) == 1 })
	if u := e.ha.Unsubscribed(); u[0] != e.ha.Offers()[0].ID {
		t.Fatalf("unsubscribed %v, want the first offer's %d", u, e.ha.Offers()[0].ID)
	}
	// The first offer's session is the idlest: each session's activity
	// is its commit, and no session signalled after.
	sessions := e.sessions(cam)
	cur := make([]uint16, 0, len(sessions))
	for _, ss := range sessions {
		cur = append(cur, ss.Id)
	}
	slices.Sort(cur)
	want := append(slices.Clone(ids[1:]), id)
	slices.Sort(want)
	if !slices.Equal(cur, want) {
		t.Fatalf("CurrentSessions %v, want %v (the first, %d, evicted)", cur, want, ids[0])
	}
}

// TestCameraMicrophoneIsNeverShownMuted: a controller that mutes a camera's
// microphone is refused, since the camera's sound goes on; no controller reads
// "muted", also not from a value the node stored earlier.
func TestCameraMicrophoneIsNeverShownMuted(t *testing.T) {
	const id = "camera.front_door"
	e := newEnv(t, expose.Rule{Assist: true}, func(o *setup) { o.camera = true })
	e.commission()
	cam := e.mustEndpoint(id)
	muted := func() bool {
		t.Helper()
		values, err := fabrictest.ReadCluster(e.ctx, e.pair, cam, csdef.ClusterID)
		if err != nil {
			t.Fatal(err)
		}
		st, _ := csdef.StateFrom(values)
		return st.MicrophoneMuted
	}
	write := func(v bool) error {
		return fabrictest.Write(e.ctx, e.pair, client.AttributeAt(cam, csdef.ClusterID, csdef.AttrMicrophoneMuted), spec.Bool(v))
	}
	if err := write(true); err == nil || muted() {
		t.Fatalf("the mute was taken: %v, muted %v", err, muted())
	}
	if err := write(false); err != nil {
		t.Fatalf("a write of the value it has: %v", err)
	}

	// A value stored before: the device leaves and comes back with it.
	av, err := device.ServerOf[csdef.Server](bridge.Device(e.ctx, e.br, id))
	if err != nil {
		t.Fatal(err)
	}
	on := true
	if err := av.Set(e.ctx, csdef.Patch{MicrophoneMuted: &on}); err != nil || !muted() {
		t.Fatalf("precondition: %v", err)
	}
	for _, exposed := range []bool{false, true} {
		e.ha.SetExposed(id, exposed)
		e.eventually("the camera's exposure", func() bool { _, ok := e.endpoint(id); return ok == exposed })
	}
	if cam = e.mustEndpoint(id); muted() {
		t.Fatal("the camera came back muted")
	}
}

// TestCameraReplacedEndsItsSessions: a camera whose endpoint is replaced, its
// name changed, ends its live view on both sides: Home Assistant's session
// is unsubscribed, and go-fabric's kit sends the controller an End. The
// controller of fabrictest serves no requestor, so the kit's attempt is what
// can be seen.
func TestCameraReplacedEndsItsSessions(t *testing.T) {
	const id = "camera.front_door"
	kit := &bridge.Records{}
	old := slog.Default()
	slog.SetDefault(slog.New(kit))
	t.Cleanup(func() { slog.SetDefault(old) })
	e := newEnv(t, expose.Rule{Assist: true}, func(o *setup) { o.camera = true })
	e.commission()
	cam := e.mustEndpoint(id)
	video := e.cameraVideo(cam)
	e.ha.SetWebRTCScript(func(o hatest.Offer) []map[string]any { return []map[string]any{hatest.SessionEvent(o.SessionID)} })
	if _, err := e.cameraSession(cam, video); err != nil {
		t.Fatal(err)
	}
	signals := len(kit.Named("camera.provider.signal.connecting"))
	e.ha.UpdateEntity(id, map[string]any{"name": "Other name"})
	e.eventually("Home Assistant's session closed", func() bool { return len(e.ha.Unsubscribed()) == 1 })
	e.eventually("the End", func() bool { return len(kit.Named("camera.provider.signal.connecting")) == signals+1 })
}

// TestCameraStreamsOfTwoControllers: two requests that do not overlap get a
// stream each, and the camera that leaves and comes back still has both as
// they were asked for.
func TestCameraStreamsOfTwoControllers(t *testing.T) {
	const id = "camera.front_door"
	e := newEnv(t, expose.Rule{Assist: true}, func(o *setup) { o.camera = true })
	e.commission()
	small, large := csdef.VideoResolutionStruct{Width: 640, Height: 480}, csdef.VideoResolutionStruct{Width: 1280, Height: 720}
	for i, r := range [][2]csdef.VideoResolutionStruct{{large, large}, {small, small}} {
		res, err := fabrictest.Invoke(e.ctx, e.pair, e.mustEndpoint(id), csdef.VideoStreamAllocateRequest{
			StreamUsage: csdef.StreamUsageLiveView, VideoCodec: csdef.VideoCodecH264, MinFrameRate: 15, MaxFrameRate: 30,
			MinResolution: r[0], MaxResolution: r[1], MinBitRate: 10000, MaxBitRate: 2000000, KeyFrameInterval: 4000,
		})
		var out csdef.VideoStreamAllocateResponse
		if err != nil || out.DecodeTLV(res.Fields) != nil || out.VideoStreamId != uint16(i+1) {
			t.Fatalf("request %d: stream %d, %v", i, out.VideoStreamId, err)
		}
	}
	for _, exposed := range []bool{false, true} {
		e.ha.SetExposed(id, exposed)
		e.eventually("the camera's exposure", func() bool { _, ok := e.endpoint(id); return ok == exposed })
	}
	values, err := fabrictest.ReadCluster(e.ctx, e.pair, e.mustEndpoint(id), csdef.ClusterID)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := csdef.StateFrom(values)
	if s := st.AllocatedVideoStreams; len(s) != 2 || s[0].MaxResolution != large || s[0].MinResolution != large || s[1].MaxResolution != small || s[1].MinResolution != small {
		t.Fatalf("streams %+v", s)
	}
}
