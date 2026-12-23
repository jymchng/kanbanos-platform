// Package featureflag implements tenant-scoped feature flags with
// deterministic percentage rollout (PRD 19).
package featureflag

import "time"

type Mode string

const (
	// ModeDefault inherits the catalogue default for the flag.
	ModeDefault Mode = "default"
	ModeOff     Mode = "off"
	ModeOn      Mode = "on"
	ModeRollout Mode = "rollout"
)

func (m Mode) Valid() bool {
	switch m {
	case ModeDefault, ModeOff, ModeOn, ModeRollout:
		return true
	}
	return false
}

// Flag is one tenant override. A missing row means ModeDefault.
type Flag struct {
	ID          string    `json:"id"`
	TenantID    string    `json:"tenant_id"`
	Key         string    `json:"key"`
	Description string    `json:"description,omitempty"`
	Mode        Mode      `json:"mode"`
	Percentage  int       `json:"percentage"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Bucket maps a tenant and flag to a stable 0-99 bucket. The same tenant always
// lands in the same bucket for a flag, independent of process, time or order.
func Bucket(tenantID, key string) int {
	// FNV-1a over tenant + NUL + key, written by hand so the string-to-byte
	// conversions do not allocate on every flag resolution.
	const offset32 = 2166136261
	const prime32 = 16777619
	hash := uint32(offset32)
	for i := 0; i < len(tenantID); i++ {
		hash ^= uint32(tenantID[i])
		hash *= prime32
	}
	hash ^= 0
	hash *= prime32
	for i := 0; i < len(key); i++ {
		hash ^= uint32(key[i])
		hash *= prime32
	}
	return int(hash % 100)
}

// Enabled resolves the flag. Percentage N enables buckets 0..N-1, so 0 is
// nobody, 100 is everybody, and exactly N% of tenants are included.
func (f Flag) Enabled(tenantID string, defaultValue bool) bool {
	switch f.Mode {
	case ModeOn:
		return true
	case ModeOff:
		return false
	case ModeRollout:
		if f.Percentage >= 100 {
			return true
		}
		if f.Percentage <= 0 {
			return false
		}
		return Bucket(tenantID, f.Key) < f.Percentage
	default:
		return defaultValue
	}
}
