package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// SourceMapping binds a raw row incarnation to a stable archive event. A row
// number alone is never an identity, even within one Desktop store.
type SourceMapping struct {
	AccountIdentity     string `json:"account_identity"`
	SourceStoreIdentity string `json:"source_store_identity"`
	SourceRowPK         int64  `json:"source_row_pk"`
	Discriminator       string `json:"discriminator"`
	EventID             string `json:"event_id"`
	MatchKind           string `json:"match_kind"`
}

// SourceObservation retains each distinct source payload once, including local
// names/paths. These are evidence, not canonical message edits.
type SourceObservation struct {
	SourceMapping
	PayloadJSON string    `json:"payload_json"`
	RecordedAt  time.Time `json:"recorded_at"`
}

func sourceState(ctx context.Context, tx *sql.Tx, key string) (string, error) {
	value, err := syncStateValue(ctx, tx, key)
	return strings.TrimSpace(value), err
}

func migrateSources(ctx context.Context, tx *sql.Tx, version int) error {
	if _, err := tx.ExecContext(ctx, sourceSchemaSQL); err != nil {
		return err
	}
	for _, col := range []struct{ name, def string }{
		{"account_identity", "text not null default ''"},
		{"source_store_identity", "text not null default ''"},
		{"source_row_pk", "integer not null default 0"},
	} {
		if err := ensureColumn(ctx, tx, "message_revisions", col.name, col.def); err != nil {
			return err
		}
	}
	if version >= 4 {
		return nil
	}
	account, err := sourceState(ctx, tx, "merge_account_identity")
	if err != nil {
		return err
	}
	source, err := sourceState(ctx, tx, "merge_source_store_identity")
	if err != nil {
		return err
	}
	if source == "" {
		candidate, err := sourceState(ctx, tx, "merge_source_path")
		if err != nil {
			return err
		}
		if strings.HasPrefix(candidate, "wa-store:") {
			source = candidate
		}
	}
	if err := backfillSources(ctx, tx, account, source); err != nil {
		return err
	}
	if account != "" && source != "" && !strings.HasPrefix(account, "wa-store:") {
		_, err = tx.ExecContext(ctx, `update message_revisions set account_identity=?, source_store_identity=?, source_row_pk=coalesce((select source_row_pk from messages where messages.event_id=message_revisions.event_id),0) where account_identity=''`, account, source)
	}
	return err
}

func txMessages(ctx context.Context, tx *sql.Tx) ([]Message, error) {
	return scanMessages(ctx, tx, `select `+messageSelectColumns+` from messages`)
}

func backfillSources(ctx context.Context, tx *sql.Tx, account, source string) error {
	if account == "" || source == "" || strings.HasPrefix(account, "wa-store:") {
		return nil
	}
	messages, err := txMessages(ctx, tx)
	if err != nil {
		return err
	}
	for _, m := range messages {
		key, _ := eventDiscriminator(m)
		m.sourceMapping = &SourceMapping{account, source, m.SourceRowPK, key, m.EventID, "legacy"}
		if err := recordSource(ctx, tx, m, m.LastSeenAt); err != nil {
			return err
		}
	}
	return nil
}

// Full identity deliberately excludes text (edits) and mutable presentation.
// For reactions MediaTitle is the target stanza, not a display caption.
func eventDiscriminator(m Message) (string, bool) {
	target := ""
	if m.RawType == whatsappReactionRawType {
		target = m.MediaTitle
	}
	ts := messageUnix(m)
	data, _ := json.Marshal([]any{m.ChatJID, m.MessageID, m.SenderJID, ts, m.FromMe, m.RawType, target})
	complete := m.ChatJID != "" && m.MessageID != "" && m.SenderJID != "" && validUnixTimestamp(ts) && (m.RawType != whatsappReactionRawType || target != "")
	return string(data), complete
}

func mappingKey(m SourceMapping) string {
	data, _ := json.Marshal([]any{m.AccountIdentity, m.SourceStoreIdentity, m.SourceRowPK, m.Discriminator})
	return string(data)
}

func resolveImportMessages(ctx context.Context, tx *sql.Tx, restore bool, stats ImportStats, input []Message, aliases map[string]string) ([]Message, error) {
	if restore || stats.SourceStoreIdentity == "" || stats.AccountIdentity == "" {
		resolved, err := resolveReusedReactionIdentities(ctx, tx, restore, input)
		if err != nil {
			return nil, err
		}
		if !restore {
			for _, m := range resolved {
				old, found, err := messageBySourcePK(ctx, tx, m.SourcePK)
				if err != nil {
					return nil, err
				}
				if found && messageIdentityConflict(old, m) {
					return nil, fmt.Errorf("message source_pk %d belongs to a different event", m.SourcePK)
				}
			}
		}
		return resolved, nil
	}
	resolved := append([]Message(nil), input...)
	for i := range resolved {
		m := &resolved[i]
		if m.SourceRowPK == 0 {
			m.SourceRowPK = m.SourcePK
		}
		m.sourceChatJID, m.sourceSenderJID = m.ChatJID, m.SenderJID
	}
	var archived []Message
	var err error
	if stats.Full {
		archived, err = txMessages(ctx, tx)
	} else {
		if err := bindKnownMessages(ctx, tx, stats, resolved); err != nil {
			return nil, err
		}
		var timestamps []int64
		for _, m := range resolved {
			if m.sourceMapping == nil {
				timestamps = append(timestamps, messageUnix(m))
			}
		}
		if len(timestamps) == 0 {
			return resolved, validateImportMessages(resolved)
		}
		archived, err = messagesAtTimestamps(ctx, tx, timestamps)
	}
	if err != nil {
		return nil, err
	}
	mappings, err := querySources(ctx, tx, sourceSelect+` where account_identity=? and source_store_identity=?
order by source_row_pk,discriminator`, stats.AccountIdentity, stats.SourceStoreIdentity)
	if err != nil {
		return nil, err
	}
	occupied, err := archivedPKs(ctx, tx)
	if err != nil {
		return nil, err
	}
	archiveEmpty := len(occupied) == 0
	byRow := map[int64][]SourceMapping{}
	byEvent := map[string]Message{}
	candidates := map[string][]Message{}
	storeEvents := map[string]bool{}
	for _, m := range archived {
		byEvent[m.EventID] = m
		key, complete := eventDiscriminator(normalizedContactMessage(m, aliases))
		if complete {
			candidates[key] = append(candidates[key], m)
		}
	}
	for _, m := range mappings {
		storeEvents[m.EventID] = true
		byRow[m.SourceRowPK] = append(byRow[m.SourceRowPK], m)
	}
	incomingCounts := map[string]int{}
	for _, m := range input {
		key, _ := eventDiscriminator(normalizedContactMessage(m, aliases))
		incomingCounts[key]++
	}
	// Legacy archives without a store fingerprint may only adopt raw bindings
	// while establishing their first fingerprint. Never infer a previous store.
	oldStore, err := sourceState(ctx, tx, "merge_source_store_identity")
	if err != nil {
		return nil, err
	}
	type legacyKey struct {
		rowPK         int64
		discriminator string
	}
	legacyCandidates := map[legacyKey][]int{}
	legacyNext := map[legacyKey]int{}
	if oldStore == "" {
		for i := range archived {
			key, _ := eventDiscriminator(archived[i])
			identity := legacyKey{archived[i].SourceRowPK, key}
			legacyCandidates[identity] = append(legacyCandidates[identity], i)
		}
	}
	for i := range resolved {
		m := &resolved[i]
		if m.sourceMapping != nil {
			continue
		}
		rawKey, _ := eventDiscriminator(*m)
		key, complete := eventDiscriminator(normalizedContactMessage(*m, aliases))
		mapping := SourceMapping{stats.AccountIdentity, stats.SourceStoreIdentity, m.SourceRowPK, rawKey, "", "separate"}
		priorRows := byRow[m.SourceRowPK]
		if idx := slices.IndexFunc(priorRows, func(p SourceMapping) bool { return p.Discriminator == rawKey }); idx >= 0 {
			mapping = priorRows[idx]
			canonical, ok := byEvent[mapping.EventID]
			if !ok {
				return nil, errors.New("source mapping references missing event")
			}
			m.SourcePK, m.EventID = canonical.SourcePK, canonical.EventID
			m.ChatJID, m.SenderJID = canonical.ChatJID, canonical.SenderJID
		} else {
			var match *Message
			// Within a known source row, ordinary attachment type changes and
			// cleared payloads retain the established event. Reactions remain
			// separate incarnations; cross-store matching still uses the full tuple.
			for _, prior := range priorRows {
				if sameSourceRowEvent(prior.Discriminator, rawKey) {
					candidate, found := byEvent[prior.EventID]
					if !found {
						return nil, errors.New("source mapping references missing event")
					}
					if match != nil && match.EventID != candidate.EventID {
						match = nil
						break
					}
					match = &candidate
					mapping.MatchKind = "source-row"
				}
			}
			if match == nil && complete && incomingCounts[key] == 1 && len(candidates[key]) == 1 && !storeEvents[candidates[key][0].EventID] {
				match = &candidates[key][0]
				mapping.MatchKind = "unique"
			}
			if oldStore == "" && match == nil {
				identity := legacyKey{m.SourceRowPK, rawKey}
				candidates := legacyCandidates[identity]
				for next := legacyNext[identity]; next < len(candidates); next++ {
					old := &archived[candidates[next]]
					if storeEvents[old.EventID] {
						legacyNext[identity] = next + 1
						continue
					}
					match = old
					mapping.MatchKind = "legacy"
					legacyNext[identity] = next + 1
					break
				}
			}
			switch {
			case match != nil:
				m.SourcePK = match.SourcePK
				m.EventID = match.EventID
				if m.ChatJID != match.ChatJID || m.SenderJID != match.SenderJID {
					mapping.MatchKind = "unique-contact"
				}
				m.ChatJID, m.SenderJID = match.ChatJID, match.SenderJID
			case archiveEmpty && !occupied[m.SourcePK]:
				// Retain first-import reader keys; all later stores allocate archive keys.
				m.EventID = messageEventID(m.SourcePK)
				mapping.MatchKind = "initial"
			default:
				digest := sha256.Sum256([]byte(mappingKey(mapping)))
				m.EventID = fmt.Sprintf("wa-event:%x", digest[:])
				m.SourcePK = syntheticMessagePKBoundary | int64(binary.BigEndian.Uint64(digest[:8])&uint64(syntheticMessagePKBoundary-1))
				for occupied[m.SourcePK] {
					m.SourcePK++
					if m.SourcePK >= 2*syntheticMessagePKBoundary {
						m.SourcePK = syntheticMessagePKBoundary
					}
				}
			}
			mapping.EventID = m.EventID
		}
		occupied[m.SourcePK] = true
		storeEvents[m.EventID] = true
		m.sourceMapping = &mapping
	}
	return resolved, validateImportMessages(resolved)
}

// All match rules require equal timestamps. A late arrival and a new message
// must not pull in the entire intervening history. Keep row order within each
// timestamp for ambiguous legacy bindings. One JSON parameter avoids the
// SQLite variable limit on a new login.
func messagesAtTimestamps(ctx context.Context, tx *sql.Tx, timestamps []int64) ([]Message, error) {
	keys, err := json.Marshal(timestamps)
	if err != nil {
		return nil, err
	}
	return scanMessages(ctx, tx, `select `+messageSelectColumns+` from messages
where ts in (select value from json_each(?)) order by ts, rowid`, string(keys))
}

func archivedPKs(ctx context.Context, tx *sql.Tx) (map[int64]bool, error) {
	rows, err := tx.QueryContext(ctx, `select source_pk from messages`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int64]bool{}
	for rows.Next() {
		var pk int64
		if err := rows.Scan(&pk); err != nil {
			return nil, err
		}
		out[pk] = true
	}
	return out, rows.Err()
}

// bindKnownMessages assigns previously imported source rows their archived
// identity, and marks those that still match the archive.
func bindKnownMessages(ctx context.Context, tx *sql.Tx, stats ImportStats, messages []Message) error {
	// On initial import or a new login every per-message probe would miss.
	var knownStore bool
	if err := tx.QueryRowContext(ctx, `select exists(select 1 from message_sources
where account_identity=? and source_store_identity=?)`, stats.AccountIdentity, stats.SourceStoreIdentity).Scan(&knownStore); err != nil {
		return err
	}
	if !knownStore {
		return nil
	}
	known, err := tx.PrepareContext(ctx, `select m.*, s.match_kind,
case when f.chat=m.chat_name and f.sender=m.sender_name and f.media=m.media_type then f.text end
from message_sources s
join (select `+messageSelectColumns+`, rowid from messages) m on m.event_id=s.event_id
left join messages_fts f on f.rowid=m.rowid
where s.account_identity=? and s.source_store_identity=? and s.source_row_pk=? and s.discriminator=?`)
	if err != nil {
		return err
	}
	defer func() { _ = known.Close() }()
	// Probe the observation key once per matching message. Joining every prior
	// payload would multiply the work after each chat or contact rename.
	observed, err := tx.PrepareContext(ctx, `select exists(select 1 from source_observations
where account_identity=? and source_store_identity=? and source_row_pk=? and discriminator=?
and payload_hash=? and payload_json=?)`)
	if err != nil {
		return err
	}
	defer func() { _ = observed.Close() }()
	for i := range messages {
		m := &messages[i]
		key, _ := eventDiscriminator(*m)
		row := known.QueryRowContext(ctx, stats.AccountIdentity, stats.SourceStoreIdentity, m.SourceRowPK, key)
		var indexedText sql.NullString
		var rowID int64
		var kind string
		archived, err := scanMessage(row, &rowID, &kind, &indexedText)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		m.sourceMapping = &SourceMapping{stats.AccountIdentity, stats.SourceStoreIdentity, m.SourceRowPK, key, archived.EventID, kind}
		m.SourcePK, m.EventID = archived.SourcePK, archived.EventID
		m.ChatJID, m.SenderJID = archived.ChatJID, archived.SenderJID
		// Match the upsert's retained quote without changing the raw observation.
		effective := *m
		if effective.ReplyToMessageID == "" {
			effective.ReplyToMessageID = archived.ReplyToMessageID
		}
		// A past observation alone cannot distinguish a reversion from a repeat.
		if !indexedText.Valid || indexedText.String != searchText(*m) ||
			!slices.Equal(columnsExceptLastSeen(effective), columnsExceptLastSeen(archived)) {
			continue
		}
		payload, err := sourcePayload(*m)
		if err != nil {
			return err
		}
		if err := observed.QueryRowContext(ctx, stats.AccountIdentity, stats.SourceStoreIdentity,
			m.SourceRowPK, key, observationHash(payload), payload).Scan(&m.matchesArchive); err != nil {
			return err
		}
	}
	return nil
}

// Only the mutable non-reaction type is ignored for an already mapped row.
func sameSourceRowEvent(a, b string) bool {
	var left, right [7]json.RawMessage
	if json.Unmarshal([]byte(a), &left) != nil || json.Unmarshal([]byte(b), &right) != nil {
		return false
	}
	if string(left[5]) == "14" || string(right[5]) == "14" {
		return false
	}
	for i := 0; i < 5; i++ {
		if string(left[i]) != string(right[i]) {
			return false
		}
	}
	return true
}

func observableMessageJSON(m Message) (string, error) {
	m.SourcePK = 0
	m.SourceRowPK = 0
	m.ChatName = ""
	// Backfilling quote metadata is not a user edit. Keep the original ID
	// in canonical revisions and raw observations for actual edits.
	m.ReplyToMessageID = ""
	m.SenderName = ""
	m.MediaPath = ""
	// Older imports swapped these derived labels. Compare their corrected
	// meaning without rewriting the payload retained as historical evidence.
	if m.RawType == 4 && m.MessageType == "location" {
		m.MessageType = "contact"
	} else if m.RawType == 5 && m.MessageType == "contact" {
		m.MessageType = "location"
	}
	return canonicalMessageJSON(m)
}

func recordSource(ctx context.Context, tx *sql.Tx, m Message, now time.Time) error {
	if m.sourceMapping == nil {
		return nil
	}
	payload, err := sourcePayload(m)
	if err != nil {
		return err
	}
	return insertObservation(ctx, tx, SourceObservation{*m.sourceMapping, payload, now})
}

// The canonical keys in this payload identify the event; raw provenance is
// explicit on the observation, including whether Desktop cleared the text.
func sourcePayload(m Message) (string, error) {
	if m.sourceChatJID != "" {
		m.ChatJID = m.sourceChatJID
	}
	if m.sourceSenderJID != "" {
		m.SenderJID = m.sourceSenderJID
	}
	payload, err := canonicalMessageJSON(m)
	if err != nil {
		return "", err
	}
	observation, err := json.Marshal(struct {
		Message        json.RawMessage `json:"message"`
		SourceTextNull bool            `json:"source_text_null"`
	}{json.RawMessage(payload), m.SourceTextNull})
	return string(observation), err
}

func insertMapping(ctx context.Context, tx *sql.Tx, m SourceMapping) error {
	_, err := tx.ExecContext(ctx, `insert into message_sources(account_identity,source_store_identity,source_row_pk,discriminator,event_id,match_kind) values(?,?,?,?,?,?) on conflict do nothing`, m.AccountIdentity, m.SourceStoreIdentity, m.SourceRowPK, m.Discriminator, m.EventID, m.MatchKind)
	return err
}

func observationHash(payload string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(payload)))
}

func insertObservation(ctx context.Context, tx *sql.Tx, o SourceObservation) error {
	if err := insertMapping(ctx, tx, o.SourceMapping); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `insert into source_observations(account_identity,source_store_identity,source_row_pk,discriminator,payload_hash,payload_json,recorded_at) values(?,?,?,?,?,?,?) on conflict do nothing`, o.AccountIdentity, o.SourceStoreIdentity, o.SourceRowPK, o.Discriminator, observationHash(o.PayloadJSON), o.PayloadJSON, unix(o.RecordedAt))
	return err
}

type sourceReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

const sourceSelect = `select account_identity,source_store_identity,source_row_pk,discriminator,event_id,match_kind from message_sources`

func readSources(ctx context.Context, db sourceReader) ([]SourceMapping, error) {
	return querySources(ctx, db, sourceSelect+` order by account_identity,source_store_identity,source_row_pk,discriminator`)
}

func querySources(ctx context.Context, db sourceReader, query string, args ...any) ([]SourceMapping, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []SourceMapping
	for rows.Next() {
		var m SourceMapping
		if err := rows.Scan(&m.AccountIdentity, &m.SourceStoreIdentity, &m.SourceRowPK, &m.Discriminator, &m.EventID, &m.MatchKind); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func readObservations(ctx context.Context, db sourceReader) ([]SourceObservation, error) {
	rows, err := db.QueryContext(ctx, `select s.account_identity,s.source_store_identity,s.source_row_pk,s.discriminator,s.event_id,s.match_kind,o.payload_json,o.recorded_at from source_observations o join message_sources s using(account_identity,source_store_identity,source_row_pk,discriminator) order by s.account_identity,s.source_store_identity,s.source_row_pk,s.discriminator,o.payload_hash`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []SourceObservation
	for rows.Next() {
		var o SourceObservation
		var at int64
		if err := rows.Scan(&o.AccountIdentity, &o.SourceStoreIdentity, &o.SourceRowPK, &o.Discriminator, &o.EventID, &o.MatchKind, &o.PayloadJSON, &at); err != nil {
			return nil, err
		}
		o.RecordedAt = fromUnix(at)
		out = append(out, o)
	}
	return out, rows.Err()
}

func restoreSources(ctx context.Context, tx *sql.Tx, data SnapshotData) error {
	if len(data.Sources) == 0 {
		return backfillSources(ctx, tx, data.AccountIdentity, data.SourceStoreIdentity)
	}
	for _, m := range data.Sources {
		if err := insertMapping(ctx, tx, m); err != nil {
			return err
		}
	}
	for _, o := range data.Observations {
		if err := insertObservation(ctx, tx, o); err != nil {
			return err
		}
	}
	return nil
}

// Called only after source validation authorizes the existing same-store legacy
// fingerprint normalization. Deferred FKs keep observations and mappings atomic.
func normalizeSourceAccount(ctx context.Context, tx *sql.Tx, account string) error {
	old, err := sourceState(ctx, tx, "merge_account_identity")
	if err != nil {
		return err
	}
	if old == "" || old == account || strings.HasPrefix(old, "wa-store:") {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `pragma defer_foreign_keys=on`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `update source_observations set account_identity=? where account_identity=?`, account, old); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `update message_sources set account_identity=? where account_identity=?`, account, old); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `update message_revisions set account_identity=? where account_identity=?`, account, old)
	return err
}
