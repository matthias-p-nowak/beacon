// Package config loads the beacon.json configuration shared by the sensor
// client and dashboard server modes.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"beacon/internal/clientid"
)

type Mode string

const (
	ModeSensor Mode = "sensor"
	ModeServer Mode = "server"
)

// Sensor describes one measurement source configured for sensor mode. The
// sensor's name (the map key in Config.Sensors) is used by the dashboard
// server to group measurements and let the user identify which machine is
// reporting.
type Sensor struct {
	Type string `json:"type"`
	// Argument is an optional type-specific parameter, e.g. which harddisk
	// for "harddisk utilization" or which host for "ping latency".
	Argument string `json:"argument,omitempty"`
}

// ColorStop maps a measurement value range to a color range, used by
// dashboard mode to render a piecewise-linear color projection.
type ColorStop struct {
	Lower float64 `json:"lower"`
	Upper float64 `json:"upper"`
	RGB1  [3]int  `json:"rgb1"`
	RGB2  [3]int  `json:"rgb2"`
}

// DashboardType describes one measurement type's color projection for dashboard mode.
type DashboardType struct {
	Type       string      `json:"type"`
	Projection []ColorStop `json:"projection"`
}

type Logging struct {
	Enabled  bool `json:"enabled"`
	MaxFiles int  `json:"max_files"`
}

// Config is the parsed contents of beacon.json.
type Config struct {
	Mode          Mode   `json:"mode"`
	RendezvousURL string `json:"rendezvous_url"`
	User          string `json:"user"`
	Password      string `json:"password"`
	// Name identifies this specific instance (distinct from the rendezvous
	// User account, which can run multiple instances) and is used to keep
	// each instance's log files separate.
	Name            string            `json:"name"`
	Sensors         map[string]Sensor `json:"sensors,omitempty"`
	DashboardTypes  []DashboardType   `json:"dashboard_types,omitempty"`
	MeasureInterval int               `json:"measure_interval_seconds"`
	Logging         Logging           `json:"logging"`
	// ClientID is the instance's LUID. It's generated once (the first time
	// this field is found missing) and persisted directly in beacon.json.
	ClientID string `json:"client_id"`
}

const DefaultPath = "beacon.json"

// placeholderValue is what writeDefault fills unguessable mandatory fields
// with; Load rejects a config that still has it, since it means the user
// never edited the auto-created file.
const placeholderValue = "changeme"

// unknownKeyPrefix marks a JSON object key that Load didn't recognize.
// Rather than silently dropping unrecognized keys (which plain
// encoding/json unmarshaling into Config would otherwise do), Load renames
// them with this prefix and leaves them in the file, so leftover/renamed
// fields (e.g. an old config's "client_id_file") stay visible instead of
// vanishing.
const unknownKeyPrefix = "X_"

// Load reads and validates a config file. If path is empty, DefaultPath is
// used. On success, it also returns a human-readable message for each
// correction made while normalizing the file: optional fields that were
// missing and got defaulted, a freshly generated client_id, and any
// unrecognized keys that got renamed. All of these are persisted back into
// the file (so it stays self-documenting) rather than encoded as comments
// inside the JSON; the caller is expected to report them (e.g. to stderr
// and its own log).
func Load(path string) (*Config, []string, error) {
	if path == "" {
		path = DefaultPath
	}

	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if writeErr := writeDefault(path); writeErr != nil {
			return nil, nil, fmt.Errorf("create default config %q: %w", path, writeErr)
		}
		return nil, nil, fmt.Errorf("config %q did not exist; created it with placeholder values -- edit it and rerun", path)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read config %q: %w", path, err)
	}

	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, nil, fmt.Errorf("parse config %q: %w", path, err)
	}

	if err := validateMandatory(path, &cfg); err != nil {
		return nil, nil, err
	}

	fixedRaw, corrections, err := fixup(raw, buildRootSchema(cfg.Mode))
	if err != nil {
		return nil, nil, fmt.Errorf("normalize config %q: %w", path, err)
	}

	if err := json.Unmarshal(fixedRaw, &cfg); err != nil {
		return nil, nil, fmt.Errorf("parse normalized config %q: %w", path, err)
	}

	if cfg.ClientID == "" {
		id, genErr := clientid.Generate()
		if genErr != nil {
			return nil, nil, fmt.Errorf("generate client_id: %w", genErr)
		}
		cfg.ClientID = id
		fixedRaw, err = setRawField(fixedRaw, "client_id", id)
		if err != nil {
			return nil, nil, fmt.Errorf("embed client_id in config %q: %w", path, err)
		}
		corrections = append(corrections, "client_id missing, generated a new one")
	}

	if len(corrections) > 0 {
		pretty, err := prettyJSON(fixedRaw)
		if err != nil {
			return nil, nil, fmt.Errorf("format corrected config %q: %w", path, err)
		}
		if err := os.WriteFile(path, pretty, 0o600); err != nil {
			return nil, nil, fmt.Errorf("persist corrected config %q: %w", path, err)
		}
	}

	return &cfg, corrections, nil
}

// validateMandatory checks fields that cannot be guessed or safely
// defaulted: identity/connection fields must be present and not left at
// their placeholder value. Everything else (including the mode-specific
// measurement list and client_id) is self-healed in fixup/Load.
func validateMandatory(path string, cfg *Config) error {
	if cfg.Mode != ModeSensor && cfg.Mode != ModeServer {
		return fmt.Errorf("config %q: mode must be %q or %q, got %q", path, ModeSensor, ModeServer, cfg.Mode)
	}
	if cfg.RendezvousURL == "" {
		return fmt.Errorf("config %q: rendezvous_url is required", path)
	}
	if cfg.User == "" || cfg.User == placeholderValue {
		return fmt.Errorf("config %q: user is required and must be edited from its placeholder value", path)
	}
	if cfg.Password == "" || cfg.Password == placeholderValue {
		return fmt.Errorf("config %q: password is required and must be edited from its placeholder value", path)
	}
	if cfg.Name == "" || cfg.Name == placeholderValue {
		return fmt.Errorf("config %q: name is required and must be edited from its placeholder value", path)
	}

	return nil
}

// --- Schema-driven normalization: fills missing optional fields with their
// defaults and renames unrecognized keys (at any nesting level) instead of
// silently dropping them. ---

type nodeKind int

const (
	kindLeaf nodeKind = iota
	kindObject
	kindMap
	kindArray
)

// fieldSchema describes the shape of one JSON value for normalization
// purposes -- just enough to tell known keys from unknown ones and to know
// which children (if any) to recurse into.
type fieldSchema struct {
	kind     nodeKind
	children map[string]childSchema // for kindObject: expected key -> spec
	elem     *fieldSchema           // for kindMap / kindArray: schema of values/elements
}

// childSchema is one expected key of a kindObject schema. defaultRaw is nil
// for fields that can't be safely defaulted (mandatory fields, or dynamic
// ones like client_id that Load fills in specially) -- those are simply
// left absent by fixup if missing.
type childSchema struct {
	schema     fieldSchema
	defaultRaw json.RawMessage
}

var leafSchema = fieldSchema{kind: kindLeaf}

var colorStopSchema = fieldSchema{
	kind: kindObject,
	children: map[string]childSchema{
		"lower": {schema: leafSchema},
		"upper": {schema: leafSchema},
		"rgb1":  {schema: leafSchema},
		"rgb2":  {schema: leafSchema},
	},
}

var dashboardTypeSchema = fieldSchema{
	kind: kindObject,
	children: map[string]childSchema{
		"type":       {schema: leafSchema},
		"projection": {schema: fieldSchema{kind: kindArray, elem: &colorStopSchema}, defaultRaw: mustJSON([]ColorStop{})},
	},
}

var sensorSchema = fieldSchema{
	kind: kindObject,
	children: map[string]childSchema{
		"type":     {schema: leafSchema},
		"argument": {schema: leafSchema},
	},
}

var loggingSchema = fieldSchema{
	kind: kindObject,
	children: map[string]childSchema{
		"enabled":   {schema: leafSchema, defaultRaw: mustJSON(true)},
		"max_files": {schema: leafSchema, defaultRaw: mustJSON(5)},
	},
}

// buildRootSchema returns the root schema for the given mode. sensors and
// dashboard_types are each only defaulted (and thus only self-healed into
// the file) for the mode that actually uses them -- a server-mode config
// has no use for an empty "sensors" list any more than a sensor-mode config
// needs "dashboard_types", so neither is forced onto the wrong mode's file.
// If the mode-irrelevant key happens to already be present, it's still
// recognized (recursed into, left alone) rather than renamed as unknown.
func buildRootSchema(mode Mode) fieldSchema {
	sensorsChild := childSchema{schema: fieldSchema{kind: kindMap, elem: &sensorSchema}}
	dashboardTypesChild := childSchema{schema: fieldSchema{kind: kindArray, elem: &dashboardTypeSchema}}

	switch mode {
	case ModeSensor:
		sensorsChild.defaultRaw = mustJSON(map[string]Sensor{})
	case ModeServer:
		dashboardTypesChild.defaultRaw = mustJSON([]DashboardType{})
	}

	return fieldSchema{
		kind: kindObject,
		children: map[string]childSchema{
			"mode":                     {schema: leafSchema},
			"rendezvous_url":           {schema: leafSchema},
			"user":                     {schema: leafSchema},
			"password":                 {schema: leafSchema},
			"name":                     {schema: leafSchema},
			"sensors":                  sensorsChild,
			"dashboard_types":          dashboardTypesChild,
			"measure_interval_seconds": {schema: leafSchema, defaultRaw: mustJSON(60)},
			"logging":                  {schema: loggingSchema, defaultRaw: mustJSON(Logging{Enabled: true, MaxFiles: 5})},
			"client_id":                {schema: leafSchema}, // dynamic: generated in Load, not defaulted here
		},
	}
}

// fixup normalizes raw against sch: missing keys with a static default get
// filled in, and object keys not present in the schema get renamed with
// unknownKeyPrefix (unless already prefixed) instead of being dropped. It's
// best-effort -- a value whose shape doesn't match sch (e.g. "logging" set
// to a string) is passed through unchanged, since Load's initial typed
// decode already rejects real structural mismatches in known fields.
func fixup(raw json.RawMessage, sch fieldSchema) (json.RawMessage, []string, error) {
	switch sch.kind {
	case kindLeaf:
		return raw, nil, nil

	case kindMap:
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			return raw, nil, nil
		}
		out := make(map[string]json.RawMessage, len(m))
		var corrections []string
		for _, key := range sortedKeys(m) {
			fixed, sub, err := fixup(m[key], *sch.elem)
			if err != nil {
				return raw, nil, err
			}
			out[key] = fixed
			corrections = append(corrections, sub...)
		}
		result, err := json.Marshal(out)
		return result, corrections, err

	case kindArray:
		var arr []json.RawMessage
		if err := json.Unmarshal(raw, &arr); err != nil {
			return raw, nil, nil
		}
		out := make([]json.RawMessage, len(arr))
		var corrections []string
		for i, elem := range arr {
			fixed, sub, err := fixup(elem, *sch.elem)
			if err != nil {
				return raw, nil, err
			}
			out[i] = fixed
			corrections = append(corrections, sub...)
		}
		result, err := json.Marshal(out)
		return result, corrections, err

	case kindObject:
		var m map[string]json.RawMessage
		if err := json.Unmarshal(raw, &m); err != nil {
			return raw, nil, nil
		}
		out := map[string]json.RawMessage{}
		var corrections []string

		for _, key := range sortedChildKeys(sch.children) {
			child := sch.children[key]
			if val, ok := m[key]; ok {
				fixed, sub, err := fixup(val, child.schema)
				if err != nil {
					return raw, nil, err
				}
				out[key] = fixed
				corrections = append(corrections, sub...)
				delete(m, key)
			} else if child.defaultRaw != nil {
				out[key] = child.defaultRaw
				corrections = append(corrections, fmt.Sprintf("%s missing, defaulted to %s", key, child.defaultRaw))
			}
			// else: mandatory or dynamically-handled field, left absent.
		}

		for _, key := range sortedKeys(m) {
			if strings.HasPrefix(key, unknownKeyPrefix) {
				out[key] = m[key]
				continue
			}
			renamed := unknownKeyPrefix + key
			out[renamed] = m[key]
			corrections = append(corrections, fmt.Sprintf("unrecognized field %q renamed to %q", key, renamed))
		}

		result, err := json.Marshal(out)
		return result, corrections, err
	}

	return raw, nil, nil
}

func sortedKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedChildKeys(m map[string]childSchema) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // only ever called with constant literals at init time
	}
	return b
}

// setRawField sets key to value's JSON encoding on the top-level object raw.
func setRawField(raw json.RawMessage, key string, value any) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	v, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	m[key] = v
	return json.Marshal(m)
}

func prettyJSON(raw json.RawMessage) ([]byte, error) {
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "", "  "); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// writeDefault creates a config file at path with placeholder values for
// fields that cannot be guessed (mode, rendezvous server, credentials) and
// sensible defaults for the rest. The caller is expected to edit the file
// and rerun -- the placeholders are never used to actually start the binary.
// client_id is left empty; Load generates and persists it on first real run.
func writeDefault(path string) error {
	defaultCfg := Config{
		Mode:          ModeSensor,
		RendezvousURL: "http://localhost:8080",
		User:          placeholderValue,
		Password:      placeholderValue,
		Name:          placeholderValue,
		Sensors: map[string]Sensor{
			"example-sensor": {Type: "cpu load"},
		},
		MeasureInterval: 60,
		Logging:         Logging{Enabled: true, MaxFiles: 5},
	}

	raw, err := json.MarshalIndent(defaultCfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode default config: %w", err)
	}

	return os.WriteFile(path, raw, 0o600)
}
