// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package ha

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"time"
)

// maxStatesPart is how many entities one part of the states holds at
// first; a part that is still too large to arrive halves it
// ([Client.statesInParts]). The figure is this module's judgement: a part of
// ordinary entities is a few hundred KiB, and a large installation takes a
// few dozen parts.
const maxStatesPart = 200

// statesInParts reads the states in several messages. get_states cannot be
// narrowed; subscribe_entities can: it answers with the states of the
// entity ids it names, in one event, and then reports their changes
// (websocket_api/commands.py:532-625 at 2026.12.2), so each part is
// subscribed, read once and unsubscribed. The ids are entity/source's:
// every entity an integration or a helper of Home Assistant made
// (websocket_api/commands.py:947-975, helpers/entity.py:94-105, :1614 at
// 2026.12.2). A state set over Home Assistant's REST API has no such entity
// and is not among them.
//
// All parts together are held to the read limit as one message is: a
// state's attributes get the bound readFrame would give them.
func (c *Client) statesInParts(ctx context.Context) ([]State, error) {
	var src map[string]json.RawMessage
	if err := c.Call(ctx, map[string]any{"type": "entity/source"}, &src); err != nil {
		return nil, fmt.Errorf("entity/source: %w", err)
	}
	ids := slices.Sorted(maps.Keys(src))
	out := make([]State, 0, len(ids))
	held := 0
	for part := range slices.Chunk(ids, int(max(c.parts.Load(), 1))) {
		raw, err := c.statesOf(ctx, part)
		if errors.Is(err, ErrReadLimit) {
			c.parts.Store(int32(max(len(part)/2, 1))) //nolint:gosec // G115: at most maxStatesPart
			return nil, fmt.Errorf("the states of the %d entities from %s to %s: %w", len(part), part[0], part[len(part)-1], err)
		}
		if err != nil {
			return nil, err
		}
		for _, id := range slices.Sorted(maps.Keys(raw)) {
			room := max(int(c.opts.ReadLimit)-held, 0)
			st, err := compressedState(id, raw[id], min(MaxStateBytes, room/attributesShare))
			if err != nil {
				c.log.Debug("ha.state_skipped", slog.String("entity_id", id), slog.String("error", err.Error()))
				continue
			}
			if st.Oversized == 0 {
				held += len(raw[id])
			}
			out = append(out, st)
		}
	}
	return out, nil
}

// statesOf reads the states of ids, which is not empty — an empty list
// is every entity to Home Assistant —, as subscribe_entities sends them.
func (c *Client) statesOf(ctx context.Context, ids []string) (map[string]json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, c.opts.CallTimeout)
	defer cancel()
	sub, err := c.Subscribe(ctx, "subscribe_entities", map[string]any{"entity_ids": ids})
	if err != nil {
		return nil, err
	}
	var first json.RawMessage
	select {
	case ev, ok := <-sub.Events():
		if !ok {
			return nil, sub.Err()
		}
		first = ev
	case <-ctx.Done():
		_ = sub.Unsubscribe(context.WithoutCancel(ctx))
		return nil, fmt.Errorf("ha: subscribe_entities: %w", ctx.Err())
	}
	if err := sub.Unsubscribe(ctx); err != nil {
		return nil, err
	}
	var ev struct {
		Added map[string]json.RawMessage `json:"a"`
	}
	if err := json.Unmarshal(first, &ev); err != nil {
		return nil, fmt.Errorf("ha: subscribe_entities: %w", err)
	}
	return ev.Added, nil
}

// compressedState is the state subscribe_entities sends for entity id: the
// state s, the attributes a, and the times lc and lu in seconds, lu only
// when it differs (homeassistant/core.py:2120-2146, const.py:933-937 at
// 2026.12.2). One over bound comes without its attributes, as State's own
// decoding has it.
func compressedState(id string, raw json.RawMessage, bound int) (State, error) {
	var v struct {
		State       string          `json:"s"`
		Attributes  json.RawMessage `json:"a"`
		LastChanged float64         `json:"lc"`
		LastUpdated *float64        `json:"lu"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return State{}, err
	}
	st := State{EntityID: id, State: v.State, LastChanged: isoTime(v.LastChanged)}
	st.LastUpdated = st.LastChanged
	if v.LastUpdated != nil {
		st.LastUpdated = isoTime(*v.LastUpdated)
	}
	if len(raw) > bound {
		st.Oversized = len(raw)
		return st, nil
	}
	if len(v.Attributes) > 0 {
		if err := json.Unmarshal(v.Attributes, &st.Attributes); err != nil {
			return State{}, err
		}
	}
	return st, nil
}

// isoTime is a time in seconds as get_states writes it.
func isoTime(sec float64) string {
	return time.UnixMicro(int64(math.Round(sec * 1e6))).UTC().Format("2006-01-02T15:04:05.000000+00:00")
}
