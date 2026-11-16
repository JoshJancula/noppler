package applog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

const (
	// DefaultRetainDays is the factory prune age.
	DefaultRetainDays = 14
	// MaxRetainDays is the highest age the UI may set.
	MaxRetainDays = 1000
	// MinRetainDays is the lowest age the UI may set.
	MinRetainDays = 1

	// DefaultMaxTotalMB is the factory total log-volume cap.
	DefaultMaxTotalMB = 25
	// MaxTotalMBLimit is the highest total cap the UI may set.
	MaxTotalMBLimit = 25
	// MinTotalMB is the lowest total cap the UI may set.
	MinTotalMB = 1

	// DefaultMaxFileBytes rotates the active log once it exceeds this size.
	DefaultMaxFileBytes = 5 << 20 // 5 MiB
)

// Deprecated constants kept as aliases for older call sites/tests.
const (
	MaxFileBytes  = DefaultMaxFileBytes
	RetainDays    = DefaultRetainDays
	MaxTotalBytes = DefaultMaxTotalMB << 20
)

// Policy is the configurable log retention policy.
type Policy struct {
	RetainDays    int   `json:"retainDays"`
	MaxTotalBytes int64 `json:"maxTotalBytes"`
}

// DefaultPolicy returns the factory retention settings.
func DefaultPolicy() Policy {
	return Policy{
		RetainDays:    DefaultRetainDays,
		MaxTotalBytes: int64(DefaultMaxTotalMB) << 20,
	}
}

// OrDefault fills zero fields with factory defaults, then clamps.
func (p Policy) OrDefault() Policy {
	d := DefaultPolicy()
	if p.RetainDays == 0 {
		p.RetainDays = d.RetainDays
	}
	if p.MaxTotalBytes == 0 {
		p.MaxTotalBytes = d.MaxTotalBytes
	}
	return p.Clamp()
}

// Clamp returns p restricted to supported ranges.
func (p Policy) Clamp() Policy {
	out := p
	if out.RetainDays < MinRetainDays {
		out.RetainDays = MinRetainDays
	}
	if out.RetainDays > MaxRetainDays {
		out.RetainDays = MaxRetainDays
	}
	minBytes := int64(MinTotalMB) << 20
	maxBytes := int64(MaxTotalMBLimit) << 20
	if out.MaxTotalBytes < minBytes {
		out.MaxTotalBytes = minBytes
	}
	if out.MaxTotalBytes > maxBytes {
		out.MaxTotalBytes = maxBytes
	}
	return out
}

// MaxTotalMB returns the total cap in whole mebibytes.
func (p Policy) MaxTotalMB() int {
	return int(p.Clamp().MaxTotalBytes >> 20)
}

// RotateBytes is the active-file rotate threshold (never above the total cap).
func (p Policy) RotateBytes() int64 {
	p = p.Clamp()
	rot := int64(DefaultMaxFileBytes)
	if rot > p.MaxTotalBytes {
		rot = p.MaxTotalBytes
	}
	return rot
}

// PolicyPath is <configDir>/log-policy.json.
func PolicyPath(configDir string) string {
	return filepath.Join(configDir, "log-policy.json")
}

// LoadPolicy reads a saved policy, or returns defaults when missing/invalid.
func LoadPolicy(configDir string) Policy {
	if configDir == "" {
		return DefaultPolicy()
	}
	b, err := os.ReadFile(PolicyPath(configDir))
	if err != nil {
		return DefaultPolicy()
	}
	var p Policy
	if err := json.Unmarshal(b, &p); err != nil {
		return DefaultPolicy()
	}
	return p.Clamp()
}

// SavePolicy writes the clamped policy to disk.
func SavePolicy(configDir string, p Policy) error {
	if configDir == "" {
		return fmt.Errorf("applog: empty config directory")
	}
	p = p.Clamp()
	if err := os.MkdirAll(configDir, 0o750); err != nil {
		return err
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	tmp := PolicyPath(configDir) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, PolicyPath(configDir))
}
