// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package bridge

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	hamapping "sukramj.dev/go-hamapping"
	"sukramj.dev/go-hamqtt/model"

	"thingfabric.dev/go-ha2fabric/internal/adapt"
	"thingfabric.dev/go-ha2fabric/internal/ha"
)

// timedUp is an upstream that records when each call was made, and whose
// calls last as long as took says.
type timedUp struct {
	*fakeUp
	took func(ha.ServiceCall) time.Duration
	from time.Time

	mu   sync.Mutex
	made []string
}

func (s *timedUp) CallService(ctx context.Context, sc ha.ServiceCall) error {
	s.mu.Lock()
	line := fmt.Sprintf("%v %s", time.Since(s.from), sc.Service)
	for _, k := range []string{"position", "brightness", "temperature", "hvac_mode"} {
		if v, ok := sc.Data[k]; ok {
			line += fmt.Sprintf(" %v", v)
		}
	}
	s.made = append(s.made, line)
	s.mu.Unlock()
	select {
	case <-time.After(s.took(sc)):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *timedUp) calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.made)
}

// timedBridge is commandBridge with the one entity id on a timedUp.
func timedBridge(t *testing.T, id string, took func(ha.ServiceCall) time.Duration) (*Bridge, *timedUp, func(context.Context, model.Command) error) {
	t.Helper()
	b, slow, regs := commandBridge(t, nil, id)
	up := &timedUp{fakeUp: slow.fakeUp, took: took, from: time.Now()}
	b.up = up
	send := b.onCommand(regs)
	return b, up, send
}

// allTake is a took of the same duration for every call.
func allTake(d time.Duration) func(ha.ServiceCall) time.Duration {
	return func(ha.ServiceCall) time.Duration { return d }
}

// method is the command of a named method.
func method(id, name, payload string) model.Command {
	e := adapt.Entity(adapt.Input{EntityID: id, State: &ha.State{EntityID: id, State: "x", Attributes: map[string]any{}}, Device: adapt.OwnDevice(id, id)})
	return model.Command{Entity: e, Method: name, Payload: []byte(payload)}
}

// TestStopDoesNotWaitForTheMovement: a cover's service may return long
// after the command, so the stop goes out beside the running call; a
// movement that waited before the stop is not sent, one asked for after it
// follows in its place.
func TestStopDoesNotWaitForTheMovement(t *testing.T) {
	const id = "cover.garage"
	for name, stop := range map[string]model.Command{
		"stop_cover":      press(id, "payload_stop"),
		"stop_cover_tilt": method(id, hamapping.MethodStopTilt, "STOP"),
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				_, up, send := timedBridge(t, id, func(sc ha.ServiceCall) time.Duration {
					if strings.HasPrefix(sc.Service, "stop") {
						return time.Second
					}
					return 5 * time.Second
				})
				send(t.Context(), press(id, "payload_open"))
				time.Sleep(time.Second)
				send(t.Context(), press(id, "payload_close")) // waits
				time.Sleep(time.Second)
				send(t.Context(), stop)
				send(t.Context(), method(id, hamapping.MethodSetPosition, "30"))
				time.Sleep(time.Minute)
				synctest.Wait()
				if got, want := up.calls(), []string{"0s open_cover", "2s " + name, "5s set_cover_position 30"}; !slices.Equal(got, want) {
					t.Fatalf("calls %q, want %q", got, want)
				}
			})
		})
	}
}

// TestNothingOvertakesAStop: what was asked for after a stop waits until the
// stop's call has ended, and of several stops behind a silent one the last
// is sent.
func TestNothingOvertakesAStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const id = "cover.garage"
		_, up, send := timedBridge(t, id, allTake(3*time.Second))
		send(t.Context(), press(id, "payload_stop"))
		send(t.Context(), press(id, "payload_open"))
		send(t.Context(), press(id, "payload_stop"))
		send(t.Context(), press(id, "payload_stop"))
		send(t.Context(), press(id, "payload_close"))
		time.Sleep(time.Minute)
		synctest.Wait()
		if got, want := up.calls(), []string{"0s stop_cover", "3s stop_cover", "6s close_cover"}; !slices.Equal(got, want) {
			t.Fatalf("calls %q, want %q", got, want)
		}
	})
}

// TestNewestValueIsSent: with a service slower than a slider the last value
// is sent, and at most one waits for the running call.
func TestNewestValueIsSent(t *testing.T) {
	for _, c := range []struct {
		id, method string
		took       time.Duration
		n          int
		payload    string
		want       []string
	}{
		{"cover.blind", hamapping.MethodSetPosition, 3 * time.Second, 6, "%d", []string{"0s set_cover_position 10", "3s set_cover_position 60"}},
		{"cover.blind", hamapping.MethodSetPosition, 9 * time.Second, 10, "%d", []string{"0s set_cover_position 10", "9s set_cover_position 100"}},
		{"light.dimmer", "", 3 * time.Second, 14, `{"state":"ON","brightness":%d}`, []string{"0s turn_on 10", "3s turn_on 140"}},
	} {
		t.Run(fmt.Sprint(c.id, " ", c.took), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				_, up, send := timedBridge(t, c.id, allTake(c.took))
				for i := 1; i <= c.n; i++ {
					send(t.Context(), method(c.id, c.method, fmt.Sprintf(c.payload, i*10)))
					time.Sleep(200 * time.Millisecond)
				}
				time.Sleep(2 * time.Minute)
				synctest.Wait()
				if got := up.calls(); !slices.Equal(got, c.want) {
					t.Fatalf("calls %q, want %q", got, c.want)
				}
			})
		})
	}
}

// TestNewerCommandReplacesItsOpposite: a waiting lock goes for the unlock
// asked for after it, so behind a silent service at most one waits.
func TestNewerCommandReplacesItsOpposite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const id = "lock.front"
		_, up, send := timedBridge(t, id, allTake(5*time.Second))
		send(t.Context(), press(id, "payload_lock"))
		for range maxWaiting {
			send(t.Context(), press(id, "payload_lock"))
			send(t.Context(), press(id, "payload_unlock"))
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if got, want := up.calls(), []string{"0s lock", "5s unlock"}; !slices.Equal(got, want) {
			t.Fatalf("calls %q, want %q", got, want)
		}
	})
}

// TestSettingsKeepTheirOrder: commands that set different things are all
// sent, in the order of their last request: a thermostat's off survives any
// number of setpoints.
func TestSettingsKeepTheirOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const id = "climate.hall"
		b, up, send := timedBridge(t, id, allTake(time.Second))
		send(t.Context(), method(id, hamapping.MethodTemperature, "20"))
		synctest.Wait()
		send(t.Context(), method(id, hamapping.MethodMode, "off"))
		for i := range maxWaiting + 1 {
			send(t.Context(), method(id, hamapping.MethodTemperature, fmt.Sprint(21+i)))
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if got, want := up.calls(), []string{"0s set_temperature 20", "1s set_hvac_mode off", "2s set_temperature 37"}; !slices.Equal(got, want) {
			t.Fatalf("calls %q, want %q", got, want)
		}
		if n := b.Status().CommandErrs; n != 0 {
			t.Fatalf("%d commands counted as failed", n)
		}
	})
}

// TestSettingBeforeAnotherKindIsKept: what waits between two commands that set
// the same may change what the first one means: a climate's setpoint is the
// heating one before a mode change and the cooling one after it, and a mode
// holds for the setpoint that follows it.
func TestSettingBeforeAnotherKindIsKept(t *testing.T) {
	const id = "climate.hall"
	mode := func(m string) model.Command { return method(id, hamapping.MethodMode, m) }
	temp := func(v string) model.Command { return method(id, hamapping.MethodTemperature, v) }
	for name, c := range map[string]struct {
		send []model.Command
		want []string
	}{
		"setpoint, mode, setpoint": {
			[]model.Command{mode("heat"), temp("21"), mode("cool"), temp("24"), temp("25")},
			[]string{"0s set_hvac_mode heat", "3s set_temperature 21", "6s set_hvac_mode cool", "9s set_temperature 25"},
		},
		"mode, setpoint, mode": {
			[]model.Command{temp("20"), mode("heat"), temp("21"), mode("cool")},
			[]string{"0s set_temperature 20", "3s set_hvac_mode heat", "6s set_temperature 21", "9s set_hvac_mode cool"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				_, up, send := timedBridge(t, id, allTake(3*time.Second))
				for _, cmd := range c.send {
					send(t.Context(), cmd)
				}
				time.Sleep(time.Minute)
				synctest.Wait()
				if got := up.calls(); !slices.Equal(got, c.want) {
					t.Fatalf("calls %q, want %q", got, c.want)
				}
			})
		})
	}
}

// TestFullQueueKeepsTheSetting: each toggle and each volume step counts, so
// they wait one by one; past the limit one of them goes, not the volume that
// was set.
func TestFullQueueKeepsTheSetting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const id = "media_player.tv"
		b, up, send := timedBridge(t, id, allTake(time.Millisecond))
		send(t.Context(), method(id, hamapping.MethodToggle, "TOGGLE"))
		send(t.Context(), method(id, hamapping.MethodVolumeLevel, "127"))
		for range maxWaiting {
			send(t.Context(), method(id, hamapping.MethodKey, "65"))
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		got := up.calls()
		if len(got) != 1+maxWaiting || !strings.HasSuffix(got[1], " volume_set") {
			t.Fatalf("calls %q", got)
		}
		if st := b.Status(); st.CommandErrs != 1 || st.LastCommand != "queue full" {
			t.Fatalf("status %+v", st)
		}
	})
}

// TestStopNamesWhatWasNotSent: commands that wait when the bridge's run
// ends, or that arrive after it, are named in the log, once per entity.
func TestStopNamesWhatWasNotSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const id = "lock.front"
		rec := &records{}
		b, up, regs := idleCommandBridge(map[string]time.Duration{id: time.Hour}, id)
		b.log = slog.New(rec)
		ctx, stop := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { b.commandLoop(ctx); close(done) }()
		synctest.Wait()
		send := b.onCommand(regs)
		send(t.Context(), press(id, "payload_unlock"))
		synctest.Wait()
		send(t.Context(), press(id, "payload_lock"))
		stop()
		<-done
		if got := up.sent(); len(got) != 1 {
			t.Fatalf("sent %q", got)
		}
		recs := rec.named("bridge.commands_unsent")
		if len(recs) != 1 || recs[0].Level != slog.LevelWarn {
			t.Fatalf("%d lines at the stop", len(recs))
		}
		attrs := map[string]string{}
		recs[0].Attrs(func(a slog.Attr) bool { attrs[a.Key] = a.Value.String(); return true })
		if attrs["entity"] != id || attrs["services"] != "lock.lock" || attrs["commands"] != "1" {
			t.Fatalf("the line says %v", attrs)
		}
		send(t.Context(), press(id, "payload_lock"))
		synctest.Wait()
		if n := len(rec.named("bridge.commands_unsent")); n != 2 {
			t.Fatalf("a command after the stop: %d lines", n)
		}
		if got := up.sent(); len(got) != 1 {
			t.Fatalf("sent after the stop: %q", got)
		}
	})
}
