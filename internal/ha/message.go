// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The go-ha2fabric Authors.

package ha

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The message types of the WebSocket API this client speaks. Home
// Assistant core at 2026.12.2:
// homeassistant/components/websocket_api/auth.py:25-28 (auth,
// auth_invalid, auth_ok, auth_required), websocket_api/messages.py:63-65
// (result), :107-109 (event), websocket_api/commands.py:824-830 (pong).
const (
	TypeAuthRequired = "auth_required"
	TypeAuth         = "auth"
	TypeAuthOK       = "auth_ok"
	TypeAuthInvalid  = "auth_invalid"
	TypeResult       = "result"
	TypeEvent        = "event"
	TypePing         = "ping"
	TypePong         = "pong"
)

// The events the daemon subscribes to. homeassistant/const.py:286
// (state_changed), homeassistant/helpers/entity_registry.py:86-88
// (entity_registry_updated), homeassistant/helpers/device_registry.py:79-81
// (device_registry_updated), homeassistant/helpers/label_registry.py:23-26
// (label_registry_updated), all at 2026.12.2. Each is in the
// SUBSCRIBE_ALLOWLIST (homeassistant/auth/permissions/events.py:30-50;
// core_config_updated at :33, label_registry_updated at :46), so none needs
// an administrator. Home Assistant fires core_config_updated after each step
// of its start, RUNNING included (homeassistant/core.py:589-591, :626-628).
const (
	EventStateChanged          = "state_changed"
	EventEntityRegistryUpdated = "entity_registry_updated"
	EventDeviceRegistryUpdated = "device_registry_updated"
	EventLabelRegistryUpdated  = "label_registry_updated"
	EventCoreConfigUpdated     = "core_config_updated"
)

// Message is one message of the WebSocket API, in either direction: the
// id-tagged envelope of a command's result or of a subscription's event,
// or one of the id-less auth messages.
type Message struct {
	ID        int64           `json:"id,omitempty"`
	Type      string          `json:"type"`
	Success   *bool           `json:"success,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *Error          `json:"error,omitempty"`
	Event     json.RawMessage `json:"event,omitempty"`
	HAVersion string          `json:"ha_version,omitempty"`
	// Message is auth_invalid's reason.
	Message string `json:"message,omitempty"`

	// err is why a command's result could not be read.
	err error
}

// Error is a failed result's error object: websocket_api/messages.py:81-104
// at 2026.12.2 (code and message; translation fields are ignored).
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Error is the code and the message, each an Excerpt: the message is an
// integration's exception text, of any length.
func (e *Error) Error() string {
	return "home assistant: " + Excerpt(e.Code) + ": " + Excerpt(e.Message)
}

// MaxErrorText bounds a text of Home Assistant in an error or a log
// record: an integration's exception text reaches the log ring, stderr
// and the status, and a controller can repeat the command that fails.
const MaxErrorText = 512

// Excerpt is s cut to MaxErrorText bytes on a character boundary, with
// the number of bytes left out.
func Excerpt(s string) string {
	if len(s) <= MaxErrorText {
		return s
	}
	cut := MaxErrorText
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "… (" + strconv.Itoa(len(s)-cut) + " more bytes)"
}

// ErrFrame is the error of a frame that is not a message.
var ErrFrame = errors.New("ha: frame is not a WebSocket API message")

// Decode reads one WebSocket frame: one message object, or the array Home
// Assistant sends when it coalesces several messages into one frame
// (websocket_api/http.py:159-186 at 2026.12.2; the client never enables
// coalescing, the decoder reads it anyway). A message without a type is
// refused.
func Decode(frame []byte) ([]Message, error) {
	frame = bytes.TrimSpace(frame)
	if len(frame) == 0 {
		return nil, ErrFrame
	}
	var out []Message
	switch frame[0] {
	case '{':
		var m Message
		if err := json.Unmarshal(frame, &m); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrFrame, err)
		}
		out = []Message{m}
	case '[':
		if err := json.Unmarshal(frame, &out); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrFrame, err)
		}
	default:
		return nil, ErrFrame
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: an empty array", ErrFrame)
	}
	for i := range out {
		if strings.TrimSpace(out[i].Type) == "" {
			return nil, fmt.Errorf("%w: message %d has no type", ErrFrame, i)
		}
		if out[i].ID < 0 {
			return nil, fmt.Errorf("%w: message %d has a negative id", ErrFrame, i)
		}
	}
	return out, nil
}

// Event is one bus event a subscription carries: core.py Event._as_dict
// (homeassistant/core.py:1463-1478 at 2026.12.2).
type Event struct {
	EventType string          `json:"event_type"`
	Data      json.RawMessage `json:"data"`
	Origin    string          `json:"origin"`
	TimeFired string          `json:"time_fired"`
}

// State is a state object: core.py State._as_dict
// (homeassistant/core.py:2054-2080 at 2026.12.2). Attributes hold the
// entity's capability attributes always and its state attributes while it
// is available (homeassistant/helpers/entity.py:1152-1166), plus
// unit_of_measurement, device_class (the registry's over the
// integration's), friendly_name and supported_features
// (entity.py:1168-1213).
type State struct {
	EntityID    string         `json:"entity_id"`
	State       string         `json:"state"`
	Attributes  map[string]any `json:"attributes"`
	LastChanged string         `json:"last_changed"`
	LastUpdated string         `json:"last_updated"`
	// Oversized is the size in bytes of a state whose attributes were
	// dropped: over MaxStateBytes, or large in a message that was too large
	// altogether (readFrame); 0 for a whole state.
	Oversized int `json:"-"`
}

// MaxStateBytes bounds one state object as it decodes. The read limit
// bounds a message, not what it decodes to: attributes of small values
// decode to many times their size, and the bridge holds every state. A
// state over the bound keeps its id, its state and its times; its
// attributes are dropped, and Oversized says so; the client logs it
// (ha.state_oversized) and the plan can name it.
const MaxStateBytes = 256 << 10

// UnmarshalJSON decodes a state object, without its attributes when it
// is over MaxStateBytes, or when they were left out as the message was read
// (readFrame).
func (s *State) UnmarshalJSON(b []byte) error {
	type whole State
	if len(b) <= MaxStateBytes {
		var w struct {
			whole
			Elided int `json:"ha2fabric_elided"`
		}
		if err := json.Unmarshal(b, &w); err != nil {
			return err
		}
		*s = State(w.whole)
		s.Oversized = max(w.Elided, 0)
		return nil
	}
	var head struct {
		EntityID    string `json:"entity_id"`
		State       string `json:"state"`
		LastChanged string `json:"last_changed"`
		LastUpdated string `json:"last_updated"`
	}
	if err := json.Unmarshal(b, &head); err != nil {
		return err
	}
	*s = State{EntityID: head.EntityID, State: head.State, LastChanged: head.LastChanged, LastUpdated: head.LastUpdated, Oversized: len(b)}
	return nil
}

// The two states that carry no value: homeassistant/const.py:303,313 at
// 2026.12.2.
const (
	StateUnknown     = "unknown"
	StateUnavailable = "unavailable"
)

// StateChanged is state_changed's data: homeassistant/core.py:136-149 at
// 2026.12.2 (entity_id, old_state, new_state; new_state null when the
// entity was removed). The old state is not read: nothing here needs it,
// and it is as large as the new one.
type StateChanged struct {
	EntityID string `json:"entity_id"`
	NewState *State `json:"new_state"`
}

// RegistryUpdated is the data of entity_registry_updated
// (homeassistant/helpers/entity_registry.py:196-214: action create, remove
// or update, entity_id, changes and old_entity_id for an update) and of
// device_registry_updated (device_id instead of entity_id), at 2026.12.2.
type RegistryUpdated struct {
	Action      string         `json:"action"`
	EntityID    string         `json:"entity_id,omitempty"`
	OldEntityID string         `json:"old_entity_id,omitempty"`
	DeviceID    string         `json:"device_id,omitempty"`
	Changes     map[string]any `json:"changes,omitempty"`
}

// LabelRegistryUpdated is the data of label_registry_updated: action
// create, remove or update and the label's id
// (homeassistant/helpers/label_registry.py:50-54 at 2026.12.2). A rename
// is an update with the same label_id (:183-223).
type LabelRegistryUpdated struct {
	Action  string `json:"action"`
	LabelID string `json:"label_id"`
}

// Label is one entry of config/label_registry/list: _entry_dict
// (homeassistant/components/config/label_registry.py:128-139 at
// 2026.12.2; color, created_at, description, icon, label_id, name,
// modified_at). The daemon reads the id and the name.
type Label struct {
	LabelID     string `json:"label_id"`
	Name        string `json:"name"`
	Icon        string `json:"icon,omitempty"`
	Color       string `json:"color,omitempty"`
	Description string `json:"description,omitempty"`
}

// EntityEntry is one entry of config/entity_registry/list: RegistryEntry
// .as_partial_dict (homeassistant/helpers/entity_registry.py:393-425 at
// 2026.12.2). The list carries no device_class, unit, capabilities or
// supported_features (those are extended_dict's, :427-440); the state's
// attributes carry them. Platform is the integration, the domain is the
// entity id's prefix.
type EntityEntry struct {
	// ID is the registry entry's id (helpers/entity_registry.py:286-288, a
	// random uuid hex). A rename of the entity id keeps it: the update
	// evolves the entry with the new entity_id only (:2150-2160, :2210).
	ID             string `json:"id"`
	EntityID       string `json:"entity_id"`
	UniqueID       string `json:"unique_id"`
	Platform       string `json:"platform"`
	DeviceID       string `json:"device_id"`
	AreaID         string `json:"area_id"`
	DisabledBy     string `json:"disabled_by"`
	HiddenBy       string `json:"hidden_by"`
	EntityCategory string `json:"entity_category"`
	// HasEntityName is the entry's has_entity_name where the list carries
	// it, nil where it does not: Home Assistant 2026.11 dropped the key
	// from the list (helpers/entity_registry.py:393-425 at 2026.12.2).
	// OriginalName is the name without the device's (:398-402, :421).
	HasEntityName *bool                     `json:"has_entity_name"`
	Name          string                    `json:"name"`
	OriginalName  string                    `json:"original_name"`
	Options       map[string]map[string]any `json:"options"`
	// Labels are the entry's label ids (helpers/entity_registry.py:289,
	// :416 in as_partial_dict).
	Labels []string `json:"labels"`
}

// Domain is the entity's domain, the entity id's prefix.
func (e *EntityEntry) Domain() string { return Domain(e.EntityID) }

// Domain is the domain of an entity id ("light" of "light.kitchen").
func Domain(entityID string) string {
	d, _, _ := strings.Cut(entityID, ".")
	return d
}

// DeviceEntry is one entry of config/device_registry/list: DeviceEntry
// .dict_repr (homeassistant/helpers/device_registry.py:814-854 at
// 2026.12.2); a child device's entry (:955-974) carries no manufacturer,
// model or versions.
type DeviceEntry struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	NameByUser       string `json:"name_by_user"`
	Manufacturer     string `json:"manufacturer"`
	Model            string `json:"model"`
	ModelID          string `json:"model_id"`
	SWVersion        string `json:"sw_version"`
	HWVersion        string `json:"hw_version"`
	SerialNumber     string `json:"serial_number"`
	AreaID           string `json:"area_id"`
	DisabledBy       string `json:"disabled_by"`
	ViaDeviceID      string `json:"via_device_id"`
	ConfigurationURL string `json:"configuration_url"`
	// Identifiers and Connections are the registry's (domain, value) and
	// (type, value) pairs. The registry declares both as tuple[str, str]
	// but validates neither element's type (helpers/device_registry.py:638,
	// :742: attr.ib(converter=set) without a type validator; :600-608
	// checks only a mac's format), so an integration's int reaches the
	// wire as a JSON number: Tuple decodes it as its decimal text.
	Identifiers []Tuple `json:"identifiers"`
	Connections []Tuple `json:"connections"`
	// Labels are the device's label ids (helpers/device_registry.py:639,
	// :841 in dict_repr).
	Labels []string `json:"labels"`
}

// Tuple is one identifier or connection of a device entry: the JSON array
// as strings. A string element is itself, null is "", and any other
// element (a number, a bool, a nested value) is its JSON text, so an
// integration's int identifier (which Home Assistant never rejects, see
// DeviceEntry) decodes as its decimal text rather than failing the whole
// config/device_registry/list result.
type Tuple []string

// UnmarshalJSON implements json.Unmarshaler.
func (t *Tuple) UnmarshalJSON(b []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	out := make(Tuple, len(raw))
	for i, r := range raw {
		r = bytes.TrimSpace(r)
		switch {
		case len(r) > 0 && r[0] == '"':
			if err := json.Unmarshal(r, &out[i]); err != nil {
				return err
			}
		case bytes.Equal(r, []byte("null")):
			out[i] = ""
		default:
			var buf bytes.Buffer
			if err := json.Compact(&buf, r); err != nil {
				return err
			}
			out[i] = buf.String()
		}
	}
	*t = out
	return nil
}

// Area is one entry of config/area_registry/list: AreaEntry.json_fragment
// (homeassistant/helpers/area_registry.py:88-98 at 2026.12.2).
type Area struct {
	AreaID string `json:"area_id"`
	Name   string `json:"name"`
}

// Config is the part of get_config's result the daemon reads: the core
// configuration (homeassistant/core_config.py:684-716 at 2026.12.2) with
// its unit_system (homeassistant/util/unit_system.py:214-225: temperature
// and the other units).
type Config struct {
	Version      string            `json:"version"`
	LocationName string            `json:"location_name"`
	UnitSystem   map[string]string `json:"unit_system"`
	// State is where Home Assistant stands in its life, and RecoveryMode
	// whether it runs in recovery mode ([Config.Ready];
	// homeassistant/core_config.py:712-714 at 2026.12.2).
	State        string `json:"state"`
	RecoveryMode bool   `json:"recovery_mode"`
}

// StateRunning is the state of a Home Assistant that has started.
const StateRunning = "RUNNING"

// NotReadyError is a Home Assistant that answers and whose lists are not
// the installation's: it has not started, or runs in recovery mode.
type NotReadyError struct {
	// State is get_config's state.
	State        string
	RecoveryMode bool
}

// Error is the reason as the status page shows it.
func (e *NotReadyError) Error() string {
	if e.RecoveryMode {
		return "Home Assistant is in recovery mode and has loaded no devices and entities; repair its configuration and restart it"
	}
	return "Home Assistant has not fully started (its state is " + strconv.Quote(Excerpt(e.State)) + ")"
}

// Ready is nil when the lists of Home Assistant are the installation's, else
// a [*NotReadyError]. While the state is NOT_RUNNING, a registered entity whose
// integration is not set up yet has no state (at the start event Home Assistant
// writes unavailable for each, helpers/entity_registry.py:3029-3039); in recovery mode the
// entity, device and label registries are loaded empty and the state is
// RUNNING all the same (homeassistant/bootstrap.py:492-504,
// helpers/registry.py:91-98 at 2026.12.2). A config without a state is a
// running one's, as the Supervisor reads it (supervisor
// homeassistant/api.py:620, 631-635 at 763328c).
func (c *Config) Ready() error {
	if c.RecoveryMode || c.State != "" && c.State != StateRunning {
		return &NotReadyError{State: c.State, RecoveryMode: c.RecoveryMode}
	}
	return nil
}

// TemperatureUnit is the configured temperature unit, "°C" when unstated.
func (c *Config) TemperatureUnit() string {
	if c != nil && c.UnitSystem["temperature"] != "" {
		return c.UnitSystem["temperature"]
	}
	return "°C"
}

// Exposed is homeassistant/expose_entity/list's result: every entity with
// the assistants it is exposed to, entities exposed to none left out
// (homeassistant/components/homeassistant/exposed_entities.py:587-610 at
// 2026.12.2).
type Exposed struct {
	Entities map[string]map[string]bool `json:"exposed_entities"`
}

// SameToAssist reports whether e and o expose the same entities to Assist.
func (e Exposed) SameToAssist(o Exposed) bool {
	in := func(a, b Exposed) bool {
		for id, to := range a.Entities {
			if to[AssistantConversation] && !b.Entities[id][AssistantConversation] {
				return false
			}
		}
		return true
	}
	return in(e, o) && in(o, e)
}

// AssistantConversation is the Assist assistant's id
// (exposed_entities.py:40 KNOWN_ASSISTANTS at 2026.12.2).
const AssistantConversation = "conversation"

// ServiceCall is one call_service command: domain, service, the service
// data and the target entity (websocket_api/commands.py:345-354 at
// 2026.12.2).
type ServiceCall struct {
	Domain   string
	Service  string
	Data     map[string]any
	EntityID string
	// NotAfter, when set, is the time after which the call is not sent any
	// more and fails with ErrExpired. Home Assistant must have sent something
	// within the last second, or answer a ping before the call goes out.
	NotAfter time.Time
}

func (s ServiceCall) String() string { return s.Domain + "." + s.Service + " " + s.EntityID }
