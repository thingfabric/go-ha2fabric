// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package camera_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	gfcamera "thingfabric.dev/go-fabric/cluster/camera"
	csdef "thingfabric.dev/go-fabric/cluster/spec/cameraavstreammanagement"
	wpdef "thingfabric.dev/go-fabric/cluster/spec/webrtctransportprovider"

	"thingfabric.dev/go-ha2fabric/internal/camera"
	"thingfabric.dev/go-ha2fabric/internal/ha"
)

// lateKit is a signaller that stores a session only after its first End, as
// the kit does for a session that ends while its offer's command still runs.
type lateKit struct {
	signaller
	unknown int
}

func (k *lateKit) End(ctx context.Context, id uint16, reason wpdef.WebRTCEndReasonEnum) error {
	k.mu.Lock()
	k.unknown--
	early := k.unknown >= 0
	k.mu.Unlock()
	if early {
		return fmt.Errorf("%w: %d", gfcamera.ErrUnknownSession, id)
	}
	return k.signaller.End(ctx, id, reason)
}

// TestEndBeforeTheKitHoldsTheSession: Home Assistant's connection ends right
// behind the offer's result: End is tried until the kit holds the session, so
// none stays in CurrentSessions. A session the kit never holds ends the
// tries, and a new offer of the id is not ended by them.
func TestEndBeforeTheKitHoldsTheSession(t *testing.T) {
	ctx := context.Background()
	lost := func(s *stream) { go s.drop(ha.ErrDisconnected) }
	t.Run("stored late", func(t *testing.T) {
		h, _ := newHost(t, &upstream{script: lost})
		kit := &lateKit{unknown: 3}
		h.Attach(kit)
		if _, err := h.ProvideOffer(ctx, offer(4)); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the end", func() bool { return slices.Equal(kit.seen(), []string{fmt.Sprintf("end 4 %d", camera.ReasonUnknown)}) })
	})
	t.Run("never stored", func(t *testing.T) {
		h, logs := newHost(t, &upstream{script: lost})
		h.Attach(&lateKit{unknown: 1000})
		if _, err := h.ProvideOffer(ctx, offer(4)); err != nil {
			t.Fatal(err)
		}
		h.Close(ctx) // waits for the relay
		if !strings.Contains(logs.String(), "msg=camera.end ") {
			t.Fatalf("log %s", logs)
		}
	})
	t.Run("offered again", func(t *testing.T) {
		up := &upstream{script: lost}
		h := camera.New(entity, up, camera.Options{Logger: slog.New(slog.DiscardHandler), RetryInterval: 50 * time.Millisecond})
		kit := &lateKit{unknown: 1}
		h.Attach(kit)
		if _, err := h.ProvideOffer(ctx, offer(4)); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the first try", func() bool { kit.mu.Lock(); defer kit.mu.Unlock(); return kit.unknown == 0 })
		up.mu.Lock()
		up.script = nil
		up.mu.Unlock()
		if _, err := h.ProvideOffer(ctx, offer(4)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(150 * time.Millisecond)
		if len(kit.seen()) != 0 {
			t.Fatalf("the new session got %q", kit.seen())
		}
		h.Close(ctx)
	})
}

// hanging is an upstream whose unsubscribes wait for their context's end.
type hanging struct{ upstream }

type hangingStream struct{ *stream }

func (s hangingStream) Unsubscribe(ctx context.Context) error {
	<-ctx.Done()
	_ = s.stream.Unsubscribe(ctx)
	return ctx.Err()
}

func (u *hanging) Subscribe(ctx context.Context, entityID, offer string) (camera.Stream, error) {
	if _, err := u.upstream.Subscribe(ctx, entityID, offer); err != nil {
		return nil, err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return hangingStream{u.streams[len(u.streams)-1]}, nil
}

// TestReplaceDoesNotWait: a new provider does not hold its caller, the
// bridge's worker, for the sessions of the old one: they end beside it, all
// within one SignalTimeout, and Close waits for them.
func TestReplaceDoesNotWait(t *testing.T) {
	const timeout = 300 * time.Millisecond
	up := &hanging{}
	h := camera.New(entity, up, camera.Options{Logger: slog.New(slog.DiscardHandler), SignalTimeout: timeout})
	sig := &signaller{}
	h.Attach(sig)
	for i := range camera.MaxSessions {
		if _, err := h.ProvideOffer(context.Background(), fill(i)); err != nil {
			t.Fatal(err)
		}
	}
	began := time.Now()
	h.Attach(&signaller{})
	if took := time.Since(began); took > timeout/2 {
		t.Errorf("Attach held its caller for %v", took)
	}
	h.Close(context.Background())
	if took := time.Since(began); took < timeout*9/10 || took > 3*timeout {
		t.Errorf("the sessions ended after %v, SignalTimeout %v", took, timeout)
	}
	if n := len(sig.seen()); n != camera.MaxSessions {
		t.Errorf("%d of %d controllers told", n, camera.MaxSessions)
	}
}

// TestEveryEndIsLoggedOnce: a session's end is one camera.session_ended line
// with its reason, whoever ends it.
func TestEveryEndIsLoggedOnce(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		reason wpdef.WebRTCEndReasonEnum
		end    func(h *camera.Host, up *upstream)
	}{
		"by the controller": {2, func(h *camera.Host, _ *upstream) { _ = h.EndSession(ctx, 1, 2) }},
		"connection lost":   {camera.ReasonUnknown, func(_ *camera.Host, up *upstream) { up.stream(0).drop(ha.ErrDisconnected) }},
		"Home Assistant":    {camera.ReasonICEFailed, func(_ *camera.Host, up *upstream) { up.stream(0).push(map[string]any{"type": "error", "code": "x"}) }},
		"no SDP":            {camera.ReasonICEFailed, func(_ *camera.Host, up *upstream) { up.stream(0).push(map[string]any{"type": "answer"}) }},
		"endpoint replaced": {camera.ReasonUnknown, func(h *camera.Host, _ *upstream) { h.Attach(&signaller{}) }},
		"camera gone":       {camera.ReasonUnknown, func(h *camera.Host, _ *upstream) { h.Close(ctx) }},
		"new offer refused": {camera.ReasonICEFailed, func(h *camera.Host, up *upstream) {
			up.offerErr = errors.New("no")
			_, _ = h.ProvideOffer(ctx, offer(1))
		}},
		"signal not received": {camera.ReasonICEFailed, func(_ *camera.Host, up *upstream) { up.stream(0).push(map[string]any{"type": "answer", "answer": "a"}) }},
	} {
		t.Run(name, func(t *testing.T) {
			up := &upstream{}
			h, logs := newHost(t, up)
			h.Attach(&signaller{answerErr: func(int) error { return errors.New("unreachable") }})
			if _, err := h.ProvideOffer(ctx, offer(1)); err != nil {
				t.Fatal(err)
			}
			c.end(h, up)
			eventually(t, "the end of Home Assistant's side", func() bool { up.stream(0).mu.Lock(); defer up.stream(0).mu.Unlock(); return up.stream(0).done })
			h.Close(ctx)
			if n := strings.Count(logs.String(), "msg=camera.session_ended "); n != 1 || !strings.Contains(logs.String(), fmt.Sprintf("session=1 reason=%d cause=", c.reason)) {
				t.Fatalf("%d lines, log %s", n, logs)
			}
		})
	}
}

// TestRepeatedFailureWarnsOnce: a controller that keeps asking for an offer
// or a still that fails writes one warning for each new reason; after a
// success the next failure warns again.
func TestRepeatedFailureWarnsOnce(t *testing.T) {
	ctx := context.Background()
	up := &upstream{ct: "image/jpeg", img: jpegOf(t, 8, 8)}
	var out bytes.Buffer
	h := camera.New(entity, up, camera.Options{Logger: slog.New(slog.NewTextHandler(&lockedWriter{w: &out}, nil))})
	defer h.Close(ctx)
	size := uint16(0)
	still := func() {
		size++ // no still is shared
		_, _ = h.CaptureSnapshot(ctx, nil, csdef.VideoResolutionStruct{Width: size, Height: 1})
	}
	ask := func() { _, _ = h.ProvideOffer(ctx, offer(1)) }
	for _, err := range []error{ha.ErrCameraOff, ha.ErrNotConnected, nil, ha.ErrNotConnected} {
		up.offerErr, up.imgErr = err, err
		for range 50 {
			still()
			ask()
		}
	}
	for _, line := range []string{"camera.snapshot_failed", "camera.offer_failed"} {
		if n := strings.Count(out.String(), line); n != 3 {
			t.Errorf("%d warnings of %s, want 3", n, line)
		}
	}
}
