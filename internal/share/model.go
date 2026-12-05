package share

import (
	"database/sql"
	"time"
)

// Share is the storage-facing view of upload metadata and blob location.
type Share struct {
	ID, Title, Visibility, PrivateKeyHash, DownloadPasswordHash string
	Encrypted                                                   bool
	CipherMeta, ZipManifest                                     string
	SecurityWarning                                             bool
	AdminMessage                                                string
	Size                                                        int64
	BlobPath, BlobSHA256, UploaderIP                            string
	ExpiresAt                                                   sql.NullString
	CreatedAt                                                   string
	PurgedAt                                                    sql.NullString
}

const (
	// PlainZIPMarker distinguishes explicit plaintext uploads from legacy rows.
	PlainZIPMarker = "plain-zip-v1"

	StatusActive  = "active"
	StatusExpired = "expired"
	StatusPurged  = "purged"
)

func (s Share) IsPlainZIP() bool {
	return !s.Encrypted && s.DownloadPasswordHash == "" && s.CipherMeta == PlainZIPMarker
}

func (s Share) HasDownloadVerifier() bool {
	return s.Encrypted && s.DownloadPasswordHash != ""
}

// ActiveRule is the single in-process definition of an active Share:
// non-purged and not expired at one instant.
type ActiveRule struct {
	now        time.Time
	encodedNow string
}

// ActiveAt fixes the active-Share rule to one UTC instant so Go classification
// and store predicates use the same timestamp.
func ActiveAt(now time.Time) ActiveRule {
	n := now.UTC()
	return ActiveRule{now: n, encodedNow: n.Format(time.RFC3339Nano)}
}

// IsExpired reports whether an optional expiry timestamp is at or before now.
func (r ActiveRule) IsExpired(exp sql.NullString) bool {
	if !exp.Valid || exp.String == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339Nano, exp.String)
	return err == nil && !t.After(r.now)
}

// IsActive reports whether the Share is visible to public/blob paths.
func (r ActiveRule) IsActive(s Share) bool {
	return !s.PurgedAt.Valid && !r.IsExpired(s.ExpiresAt)
}

// Status collapses purge and expiry metadata into active, expired, or purged.
func (r ActiveRule) Status(s Share) string {
	if s.PurgedAt.Valid {
		return StatusPurged
	}
	if r.IsExpired(s.ExpiresAt) {
		return StatusExpired
	}
	return StatusActive
}

// IsPurgeable reports whether a share has expired and its blob and metadata
// should be removed. Expiry immediately releases the Share's storage capacity.
func (r ActiveRule) IsPurgeable(exp sql.NullString) bool {
	return r.IsExpired(exp)
}
