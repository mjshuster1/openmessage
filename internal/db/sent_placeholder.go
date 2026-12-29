package db

import (
	"database/sql"
	"strings"
	"sync"
)

// A Google send is stored right away under its tmp_ ID, and the phone then
// reports the real message. The report should name that tmp_ ID, but phones
// leave it empty, so the placeholder stayed beside the real message and every
// text sent from here showed twice (2026-12-29). The functions here also pair
// the two by conversation, text and time. internal/storage/sqlite/
// uncorrelated_echo.go does the same job for the v2 store.

const (
	// The placeholder is stamped by this machine after Google accepts the
	// send, the real message by the phone. Seen: -0.6 s to +3.7 s apart. The
	// phone may be slow to send, so the window reaches further forward.
	placeholderMaxEarlyMS = int64(10 * 1000)
	placeholderMaxLateMS  = int64(2 * 60 * 1000)
)

// settledEchoes remembers which real messages already replaced a placeholder.
// The phone reports a message again on each status change, and without this a
// second report could remove the placeholder of a later identical text.
type settledEchoes struct {
	mu  sync.Mutex
	ids map[string]bool
}

func (e *settledEchoes) add(id string) {
	if e.ids == nil {
		e.ids = map[string]bool{}
	}
	e.ids[id] = true
}

// sentPlaceholderSQL selects placeholders of sends Google accepted. A failed
// send keeps its row: that is how the user learns it failed.
const sentPlaceholderSQL = `
	substr(message_id, 1, 4) = 'tmp_' AND is_from_me = 1
	AND source_platform = 'sms' AND status NOT LIKE 'OUTGOING_FAILED%'
`

type outgoingRow struct {
	id, conversationID, body string
	timestampMS              int64
	hasMedia                 bool
}

// sameSend reports whether real can be the message placeholder stands for,
// and how far apart their stamps are. The phone re-encodes pictures, so for
// media only its presence is compared.
func sameSend(placeholder, real outgoingRow) (gapMS int64, ok bool) {
	gap := real.timestampMS - placeholder.timestampMS
	if gap < -placeholderMaxEarlyMS || gap > placeholderMaxLateMS ||
		placeholder.conversationID != real.conversationID ||
		placeholder.hasMedia != real.hasMedia ||
		strings.TrimSpace(placeholder.body) != strings.TrimSpace(real.body) {
		return 0, false
	}
	return max(gap, -gap), true
}

// SettleSentPlaceholder removes the placeholder that m, a stored message from
// Google, replaces. tmpID is the ID the phone named, usually empty. It reports
// the removed placeholder's ID, or "" when there was none (a text typed on the
// phone, or one already settled).
func (s *Store) SettleSentPlaceholder(m *Message, tmpID string) (string, error) {
	if m == nil || !m.IsFromMe || strings.HasPrefix(m.MessageID, "tmp_") {
		return "", nil
	}
	s.settled.mu.Lock()
	defer s.settled.mu.Unlock()

	if tmpID != "" && tmpID != m.MessageID {
		if err := s.DeleteMessageByID(tmpID); err != nil {
			return "", err
		}
		s.settled.add(m.MessageID)
		return tmpID, nil
	}
	if s.settled.ids[m.MessageID] {
		return "", nil
	}
	placeholders, err := s.outgoingRows(sentPlaceholderSQL+`
		AND conversation_id = ? AND timestamp_ms BETWEEN ? AND ?`,
		m.ConversationID, m.TimestampMS-placeholderMaxLateMS, m.TimestampMS+placeholderMaxEarlyMS)
	if err != nil {
		return "", err
	}
	real := outgoingRow{
		conversationID: m.ConversationID, body: m.Body,
		timestampMS: m.TimestampMS, hasMedia: m.MediaID != "",
	}
	best, bestGap := "", int64(0)
	for _, p := range placeholders {
		if gap, ok := sameSend(p, real); ok && (best == "" || gap < bestGap) {
			best, bestGap = p.id, gap
		}
	}
	if best == "" {
		return "", nil
	}
	if err := s.DeleteMessageByID(best); err != nil {
		return "", err
	}
	s.settled.add(m.MessageID)
	return best, nil
}

// RepairSentPlaceholders removes stored placeholders whose real message is
// stored too, each real message accounting for one placeholder at most.
func (s *Store) RepairSentPlaceholders() (int, error) {
	s.settled.mu.Lock()
	defer s.settled.mu.Unlock()

	placeholders, err := s.outgoingRows(sentPlaceholderSQL + ` ORDER BY timestamp_ms, message_id`)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, p := range placeholders {
		reals, err := s.outgoingRows(`
			substr(message_id, 1, 4) != 'tmp_' AND is_from_me = 1 AND source_platform = 'sms'
			AND conversation_id = ? AND timestamp_ms BETWEEN ? AND ?`,
			p.conversationID, p.timestampMS-placeholderMaxEarlyMS, p.timestampMS+placeholderMaxLateMS)
		if err != nil {
			return removed, err
		}
		best, bestGap := "", int64(0)
		for _, r := range reals {
			if gap, ok := sameSend(p, r); ok && !s.settled.ids[r.id] && (best == "" || gap < bestGap) {
				best, bestGap = r.id, gap
			}
		}
		if best == "" {
			continue
		}
		if err := s.DeleteMessageByID(p.id); err != nil {
			return removed, err
		}
		s.settled.add(best)
		removed++
	}
	return removed, nil
}

func (s *Store) outgoingRows(where string, args ...any) ([]outgoingRow, error) {
	rows, err := s.db.Query(`
		SELECT message_id, conversation_id, body, timestamp_ms, COALESCE(media_id, '')
		FROM messages WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []outgoingRow
	for rows.Next() {
		var r outgoingRow
		var body sql.NullString
		var mediaID string
		if err := rows.Scan(&r.id, &r.conversationID, &body, &r.timestampMS, &mediaID); err != nil {
			return nil, err
		}
		r.body, r.hasMedia = body.String, mediaID != ""
		out = append(out, r)
	}
	return out, rows.Err()
}
