package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Google message and conversation IDs are row numbers on the phone. A new,
// reset or restored phone counts from the start again, so a new text can carry
// the ID of an old, unrelated one, and a new thread the ID of someone else's.
// Upserting by ID then replaces the old text or mixes two people's threads.
//
// Before that happens the old row moves to an archived ID ("prev-<id>-<time>").
// The new row keeps the phone's ID, which later status, media and reaction
// updates use. (The v2 store has its own guards: internal/ingest/idspace.go.)

// reusedIDGapMS is how far apart two timestamps under one ID must be before
// they count as two messages: updates to one message keep its time, give or
// take a send delay.
const reusedIDGapMS = 60 * 60 * 1000

func isPhoneIDPlatform(platform string) bool {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "", "sms", "rcs":
		return true
	}
	return false
}

// isReusedMessageID reports whether next is a different message from old,
// though both have the same phone ID.
func isReusedMessageID(old, next *Message) bool {
	if old.TimestampMS <= 0 || next.TimestampMS <= 0 {
		return false
	}
	gap := next.TimestampMS - old.TimestampMS
	if gap < 0 {
		gap = -gap
	}
	if gap < reusedIDGapMS {
		return false
	}
	if old.Body == "" && old.MediaID == "" {
		return false // a placeholder whose content arrived later
	}
	if next.Body == "" && next.MediaID == "" && old.ConversationID == next.ConversationID {
		return false // a status update
	}
	// Sending a failed message again keeps its ID and text but moves its time.
	resent := old.IsFromMe && next.IsFromMe && old.ConversationID == next.ConversationID && old.Body == next.Body
	return !resent
}

// archiveReusedMessageTx moves the stored message aside when m reuses its ID.
func (s *Store) archiveReusedMessageTx(tx *sql.Tx, m *Message) error {
	if !isPhoneIDPlatform(m.SourcePlatform) {
		return nil
	}
	old := &Message{}
	err := tx.QueryRow(`SELECT conversation_id, body, media_id, timestamp_ms, is_from_me, source_platform FROM messages WHERE message_id = ?`, m.MessageID).
		Scan(&old.ConversationID, &old.Body, &old.MediaID, &old.TimestampMS, &old.IsFromMe, &old.SourcePlatform)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !isPhoneIDPlatform(old.SourcePlatform) || !isReusedMessageID(old, m) {
		return nil
	}
	archived, err := freeIDTx(tx, "messages", "message_id", fmt.Sprintf("prev-%s-%d", m.MessageID, old.TimestampMS))
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE messages SET message_id = ? WHERE message_id = ?`, archived, m.MessageID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE messages SET reply_to_id = ? WHERE reply_to_id = ? AND conversation_id = ?`, archived, m.MessageID, old.ConversationID); err != nil {
		return err
	}
	return s.syncMessageSearchIndex(tx, archived, old.Body)
}

func (s *Store) archiveReusedConversation(c *Conversation) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	old, err := getConversationTx(tx, c.ConversationID)
	if err != nil {
		return err
	}
	if err := archiveReusedConversationTx(tx, old, c); err != nil {
		return err
	}
	return tx.Commit()
}

// archiveReusedConversationTx moves a stored thread, with its messages, drafts
// and scheduled sends, to an archived ID when the snapshot c describes a thread
// with entirely different people.
func archiveReusedConversationTx(tx *sql.Tx, old, c *Conversation) error {
	if old == nil || !isPhoneIDPlatform(c.SourcePlatform) || !isPhoneIDPlatform(old.SourcePlatform) {
		return nil
	}
	oldPeople, newPeople := peerKeys(old.Participants), peerKeys(c.Participants)
	if len(oldPeople) == 0 || len(newPeople) == 0 {
		return nil
	}
	for key := range newPeople {
		if oldPeople[key] {
			return nil
		}
	}

	// A text can arrive before its thread's snapshot. Whatever came from the new
	// people on stays; everything before that belongs to the old thread.
	firstNew := int64(-1)
	rows, err := tx.Query(`SELECT sender_number, timestamp_ms FROM messages WHERE conversation_id = ? AND is_from_me = 0 ORDER BY timestamp_ms`, c.ConversationID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var number string
		var ts int64
		if err := rows.Scan(&number, &ts); err != nil {
			rows.Close()
			return err
		}
		if newPeople[peerKey(number)] {
			firstNew = ts
			break
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	archived, err := freeIDTx(tx, "conversations", "conversation_id", fmt.Sprintf("prev-%s-%d", c.ConversationID, old.LastMessageTS))
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE conversations SET conversation_id = ?, unread_count = 0 WHERE conversation_id = ?`, archived, c.ConversationID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE messages SET conversation_id = ? WHERE conversation_id = ? AND (? < 0 OR timestamp_ms < ?)`, archived, c.ConversationID, firstNew, firstNew); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE conversations SET last_message_ts = COALESCE((SELECT MAX(timestamp_ms) FROM messages WHERE conversation_id = ?), last_message_ts) WHERE conversation_id = ?`, archived, archived); err != nil {
		return err
	}
	// Left behind, these would be sent to the new people.
	for _, table := range []string{"drafts", "scheduled_messages"} {
		if _, err := tx.Exec(`UPDATE `+table+` SET conversation_id = ? WHERE conversation_id = ?`, archived, c.ConversationID); err != nil {
			return err
		}
	}
	return nil
}

// freeIDTx returns id, or id with a suffix when it is already taken.
func freeIDTx(tx *sql.Tx, table, column, id string) (string, error) {
	for n := 1; ; n++ {
		candidate := id
		if n > 1 {
			candidate = fmt.Sprintf("%s-%d", id, n)
		}
		var taken int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM `+table+` WHERE `+column+` = ?`, candidate).Scan(&taken); err != nil {
			return "", err
		}
		if taken == 0 {
			return candidate, nil
		}
	}
}

// peerKeys returns the other people in a participants JSON array.
func peerKeys(participants string) map[string]bool {
	var people []struct {
		Number string `json:"number"`
		IsMe   bool   `json:"is_me"`
	}
	if json.Unmarshal([]byte(participants), &people) != nil {
		return nil
	}
	keys := map[string]bool{}
	for _, p := range people {
		if key := peerKey(p.Number); key != "" && !p.IsMe {
			keys[key] = true
		}
	}
	return keys
}

// peerKey compares numbers by their last 10 digits, so +1 555… and (555)…
// match, and anything without digits (an email or a business name) as text.
func peerKey(number string) string {
	number = strings.ToLower(strings.TrimSpace(number))
	if strings.Contains(number, "@") {
		return number
	}
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, number)
	if digits == "" {
		return number
	}
	if len(digits) > 10 {
		digits = digits[len(digits)-10:]
	}
	return digits
}
