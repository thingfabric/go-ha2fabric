// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package camera_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	hamapping "sukramj.dev/go-hamapping"
	"sukramj.dev/go-hamqtt/model"
	gfcamera "thingfabric.dev/go-fabric/cluster/camera"
	csdef "thingfabric.dev/go-fabric/cluster/spec/cameraavstreammanagement"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/device"

	"thingfabric.dev/go-ha2fabric/internal/camera"
	"thingfabric.dev/go-ha2fabric/internal/surface"
)

// builtCamera is a host attached to the Camera go-hamapping's row builds on
// it, and the device's stream management.
func builtCamera(t *testing.T) (*camera.Host, *csdef.Server) {
	t.Helper()
	h, _ := newHost(t, &upstream{})
	e := &model.Basic{EntityKey: entity, EntityPlatform: "camera", Description: model.Description{
		Name: model.Localized{Default: "Front door"}, Extra: map[string]any{"supported_features": 2},
	}}
	dev := &model.Device{Identity: model.Identity{IDs: []model.Identifier{{Namespace: "test", Value: entity}}}, Name: model.Localized{Default: "Front door"}}
	p, verdicts, err := hamapping.Map(surface.Policies(), dev, []model.Entity{e}, hamapping.Options{Ports: func(model.Entity) any { return h }})
	if err != nil {
		t.Fatal(err)
	}
	devs, err := p.Build(t.Context())
	if err != nil || len(devs) != 1 {
		t.Fatalf("%d devices, %v, %+v", len(devs), err, verdicts)
	}
	if err := h.AttachDevice(devs[0]); err != nil {
		t.Fatal(err)
	}
	av, err := device.ServerOf[csdef.Server](devs[0])
	if err != nil {
		t.Fatal(err)
	}
	return h, av
}

func res(w, h uint16) csdef.VideoResolutionStruct {
	return csdef.VideoResolutionStruct{Width: w, Height: h}
}

func video(codec csdef.VideoCodecEnum, lo, hi csdef.VideoResolutionStruct) csdef.VideoStreamAllocateRequest {
	return csdef.VideoStreamAllocateRequest{
		StreamUsage: csdef.StreamUsageLiveView, VideoCodec: codec, MinFrameRate: 15, MaxFrameRate: 30,
		MinResolution: lo, MaxResolution: hi, MinBitRate: 10000, MaxBitRate: 2000000, KeyFrameInterval: 4000,
	}
}

// TestStreamsDoNotMeet: a request an allocated stream covers takes that
// stream, one it does not cover gets a stream of its own, so none is narrowed
// to what no picture meets; past MaxStreams the answer is RESOURCE_EXHAUSTED,
// and a deallocated id is free again.
func TestStreamsDoNotMeet(t *testing.T) {
	_, av := builtCamera(t)
	invoke := func(cmd datatype.CommandID, req any) (any, error) {
		return av.Underlying().MatterInvoke(t.Context(), cmd, req)
	}
	allocate := func(req csdef.VideoStreamAllocateRequest) (uint16, error) {
		out, err := invoke(csdef.CmdVideoStreamAllocate, req)
		if err != nil {
			return 0, err
		}
		return out.(csdef.VideoStreamAllocateResponse).VideoStreamId, nil
	}
	for i, c := range []struct {
		req  csdef.VideoStreamAllocateRequest
		want uint16
	}{
		{video(csdef.VideoCodecH264, res(1280, 720), res(1920, 1080)), 1},
		{video(csdef.VideoCodecH264, res(320, 240), res(640, 480)), 2},
		{video(csdef.VideoCodecHevc, res(320, 240), res(640, 480)), 3},
		{video(csdef.VideoCodecH264, res(1280, 720), res(1280, 720)), 1},
	} {
		if id, err := allocate(c.req); err != nil || id != c.want {
			t.Fatalf("request %d got stream %d, %v, want %d", i, id, err, c.want)
		}
	}
	for _, s := range av.Get(t.Context()).AllocatedVideoStreams {
		if s.MinResolution.Width > s.MaxResolution.Width || s.MinResolution.Height > s.MaxResolution.Height {
			t.Errorf("stream %d from %v to %v", s.VideoStreamId, s.MinResolution, s.MaxResolution)
		}
	}
	for n := uint16(4); n <= camera.MaxStreams; n++ {
		if id, err := allocate(video(csdef.VideoCodecAv1, res(n, n), res(n, n))); err != nil || id != n {
			t.Fatalf("stream %d, %v, want %d", id, err, n)
		}
	}
	_, err := allocate(video(csdef.VideoCodecAv1, res(99, 99), res(99, 99)))
	if se, ok := errors.AsType[contract.StatusError](err); !ok || se.Status != contract.StatusResourceExhausted {
		t.Fatalf("one stream too many: %v", err)
	}
	if _, err := invoke(csdef.CmdVideoStreamDeallocate, csdef.VideoStreamDeallocateRequest{VideoStreamId: 2}); err != nil {
		t.Fatal(err)
	}
	if id, err := allocate(video(csdef.VideoCodecAv1, res(99, 99), res(99, 99))); err != nil || id != 2 {
		t.Fatalf("after a stream was given back: %d, %v", id, err)
	}

	still := func(quality uint8) csdef.SnapshotStreamAllocateRequest {
		return csdef.SnapshotStreamAllocateRequest{ImageCodec: csdef.ImageCodecJpeg, MaxFrameRate: 30, MinResolution: res(320, 240), MaxResolution: res(1920, 1080), Quality: quality}
	}
	for i, c := range []struct {
		quality uint8
		want    uint16
	}{{80, 1}, {80, 1}, {50, 2}} {
		out, err := invoke(csdef.CmdSnapshotStreamAllocate, still(c.quality))
		if err != nil || out.(csdef.SnapshotStreamAllocateResponse).SnapshotStreamId != c.want {
			t.Fatalf("snapshot request %d got %+v, %v, want stream %d", i, out, err, c.want)
		}
	}
}

// TestAutomaticStreamIsAnAllocatedOne: an offer that leaves the video stream
// to the camera gets one that is allocated.
func TestAutomaticStreamIsAnAllocatedOne(t *testing.T) {
	h, av := builtCamera(t)
	for _, r := range []csdef.VideoStreamAllocateRequest{video(csdef.VideoCodecH264, res(1, 1), res(2, 2)), video(csdef.VideoCodecAv1, res(1, 1), res(2, 2))} {
		if _, err := av.Underlying().MatterInvoke(t.Context(), csdef.CmdVideoStreamAllocate, r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := av.Underlying().MatterInvoke(t.Context(), csdef.CmdVideoStreamDeallocate, csdef.VideoStreamDeallocateRequest{VideoStreamId: 1}); err != nil {
		t.Fatal(err)
	}
	args := offer(1)
	args.VideoStreams = &[]uint16{}
	ss, err := h.ProvideOffer(t.Context(), args)
	if err != nil || ss.VideoStreams == nil || !slices.Equal(*ss.VideoStreams, []uint16{2}) {
		t.Fatalf("video streams %v, %v", ss.VideoStreams, err)
	}
}

// TestRestoredDropsImpossibleStreams: of the streams a store brings back, one
// whose smallest value is above its largest goes, the others stay.
func TestRestoredDropsImpossibleStreams(t *testing.T) {
	h, av := builtCamera(t)
	good := csdef.VideoStreamStruct{VideoStreamId: 2, StreamUsage: csdef.StreamUsageLiveView, MinFrameRate: 15, MaxFrameRate: 30, MinResolution: res(320, 240), MaxResolution: res(640, 480), MinBitRate: 1, MaxBitRate: 2, KeyFrameInterval: 4000}
	bad := good
	bad.VideoStreamId, bad.MinResolution = 1, res(1280, 720)
	still := csdef.SnapshotStreamStruct{SnapshotStreamId: 1, FrameRate: 30, MinResolution: res(1280, 720), MaxResolution: res(640, 480), Quality: 80}
	kit := av.Underlying().(*gfcamera.AvStream)
	if err := kit.RestoreAttributes(context.Background(), csdef.Patch{AllocatedVideoStreams: &[]csdef.VideoStreamStruct{bad, good}, AllocatedSnapshotStreams: &[]csdef.SnapshotStreamStruct{still}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := h.Restored(t.Context()); err != nil {
			t.Fatal(err)
		}
		st := av.Get(t.Context())
		if len(st.AllocatedVideoStreams) != 1 || st.AllocatedVideoStreams[0].VideoStreamId != 2 || len(st.AllocatedSnapshotStreams) != 0 {
			t.Fatalf("video %+v, snapshot %+v", st.AllocatedVideoStreams, st.AllocatedSnapshotStreams)
		}
	}
}
