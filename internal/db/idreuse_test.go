package db

import (
	"testing"
	"time"
)

const dayMS = int64(24 * 60 * 60 * 1000)

func mustSave(t *testing.T, s *Store, m Message) {
	t.Helper()
	if err := s.UpsertMessage(&m); err != nil {
		t.Fatal(err)
	}
}

func bodies(t *testing.T, s *Store, conv string) map[string]string {
	t.Helper()
	msgs, err := s.GetMessagesByConversation(conv, 100)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, m := range msgs {
		out[m.MessageID] = m.Body
	}
	return out
}

func TestReusedMessageIDKeepsTheOldText(t *testing.T) {
	s := newTestStore(t)
	mustSave(t, s, Message{MessageID: "100", ConversationID: "5", SenderNumber: "+15550001111", Body: "old text", TimestampMS: dayMS})
	mustSave(t, s, Message{MessageID: "101", ConversationID: "5", Body: "a reply", ReplyToID: "100", TimestampMS: dayMS + 1})
	for range 2 { // the new text, then the phone sending it again
		mustSave(t, s, Message{MessageID: "100", ConversationID: "9", SenderNumber: "+15550002222", Body: "new text", TimestampMS: 90 * dayMS})
	}
	if got := bodies(t, s, "9"); len(got) != 1 || got["100"] != "new text" {
		t.Fatalf("new thread = %v", got)
	}
	archived := "prev-100-86400000"
	if got := bodies(t, s, "5"); len(got) != 2 || got[archived] != "old text" {
		t.Fatalf("old thread = %v", got)
	}
	if m, err := s.GetMessageByID("101"); err != nil || m.ReplyToID != archived {
		t.Fatalf("reply = %+v, %v", m, err)
	}
	for _, query := range []string{"old text", "new text"} {
		if hits, err := s.searchMessagesFTS(query, SearchFilter{Limit: 5}); err != nil || len(hits) != 1 {
			t.Fatalf("search %q = %v, %v", query, hits, err)
		}
	}
}

func TestSameMessageUpdatesAreNotReuse(t *testing.T) {
	base := Message{ConversationID: "5", Body: "hi", TimestampMS: 10 * dayMS}
	with := func(edit func(*Message)) Message { m := base; edit(&m); return m }
	for name, tc := range map[string]struct{ old, next Message }{
		"edited body":        {base, with(func(m *Message) { m.Body = "hi!" })},
		"moved thread":       {base, with(func(m *Message) { m.ConversationID = "6" })},
		"late status":        {base, with(func(m *Message) { m.Body = ""; m.TimestampMS += dayMS })},
		"no time":            {base, with(func(m *Message) { m.TimestampMS = 0; m.Body = "x" })},
		"downloaded later":   {with(func(m *Message) { m.Body = "" }), with(func(m *Message) { m.TimestampMS += dayMS })},
		"failed, sent again": {with(func(m *Message) { m.IsFromMe = true }), with(func(m *Message) { m.IsFromMe = true; m.TimestampMS += dayMS })},
	} {
		if isReusedMessageID(&tc.old, &tc.next) {
			t.Errorf("%s: taken for another message", name)
		}
	}
}

func TestReusedConversationIDKeepsPeopleApart(t *testing.T) {
	s := newTestStore(t)
	snapshot := func(name, number string, ts int64) {
		t.Helper()
		if err := s.ApplyConversationSnapshot(&Conversation{ConversationID: "5", Name: name, LastMessageTS: ts,
			Participants: `[{"name":"` + name + `","number":"` + number + `"},{"number":"+15559990000","is_me":true}]`}); err != nil {
			t.Fatal(err)
		}
	}
	snapshot("Alice", "+15550001111", dayMS)
	mustSave(t, s, Message{MessageID: "1", ConversationID: "5", SenderNumber: "+15550001111", Body: "from Alice", TimestampMS: dayMS})
	mustSave(t, s, Message{MessageID: "2", ConversationID: "5", IsFromMe: true, Body: "to Alice", TimestampMS: dayMS + 1})
	if err := s.UpsertDraft(&Draft{DraftID: "d", ConversationID: "5", Body: "for Alice"}); err != nil {
		t.Fatal(err)
	}
	snapshot("Alice", "(555) 000-1111", dayMS+1) // the same person, written differently
	if got := bodies(t, s, "5"); len(got) != 2 {
		t.Fatalf("Alice's own update split her thread: %v", got)
	}

	// The new phone gives ID 5 to Bob, and his text arrives before the thread.
	mustSave(t, s, Message{MessageID: "7", ConversationID: "5", SenderNumber: "+15550002222", Body: "from Bob", TimestampMS: 90 * dayMS})
	snapshot("Bob", "+15550002222", 90*dayMS)
	if got := bodies(t, s, "5"); len(got) != 1 || got["7"] != "from Bob" {
		t.Fatalf("Bob's thread = %v", got)
	}
	archived := "prev-5-86400001"
	if got := bodies(t, s, archived); len(got) != 2 || got["1"] != "from Alice" || got["2"] != "to Alice" {
		t.Fatalf("Alice's thread = %v", got)
	}
	if c, err := s.GetConversation(archived); err != nil || c.Name != "Alice" || c.LastMessageTS != dayMS+1 {
		t.Fatalf("archived = %+v, %v", c, err)
	}
	if drafts, err := s.ListDrafts("5"); err != nil || len(drafts) != 0 {
		t.Fatalf("Alice's draft would go to Bob: %v, %v", drafts, err)
	}
}

func TestSaveMessageRetriesAFailedWrite(t *testing.T) {
	s := newTestStore(t)
	s.retry.first = 10 * time.Millisecond
	pragma := func(v string) {
		t.Helper()
		if _, err := s.db.Exec("PRAGMA query_only=" + v); err != nil {
			t.Fatal(err)
		}
	}
	pragma("ON") // every write fails, as on a full disk
	for _, m := range []Message{
		{MessageID: "a", ConversationID: "c", Body: "first", TimestampMS: 1},
		{MessageID: "b", ConversationID: "c", Body: "second", TimestampMS: 2},
		{MessageID: "a", ConversationID: "c", Body: "first, edited", TimestampMS: 1},
	} {
		if s.SaveMessage(&m) == nil {
			t.Fatal("write worked; the test needs it to fail")
		}
	}
	if n := s.UnsavedMessages(); n != 2 {
		t.Fatalf("waiting = %d, want 2", n)
	}
	pragma("OFF")
	for deadline := time.Now().Add(5 * time.Second); s.UnsavedMessages() > 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never saved")
		}
	}
	if got := bodies(t, s, "c"); got["a"] != "first, edited" || got["b"] != "second" {
		t.Fatalf("stored = %v", got)
	}
}
