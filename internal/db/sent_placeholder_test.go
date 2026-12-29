package db

import "testing"

const sentAt = int64(1_798_575_092_786)

func putOutgoing(t *testing.T, s *Store, id, conv, body string, ts int64, status, mediaID string) *Message {
	t.Helper()
	m := &Message{MessageID: id, ConversationID: conv, Body: body, TimestampMS: ts, Status: status, IsFromMe: true, MediaID: mediaID}
	if err := s.UpsertMessage(m); err != nil {
		t.Fatal(err)
	}
	return m
}

func settle(t *testing.T, s *Store, m *Message, tmpID string) string {
	t.Helper()
	got, err := s.SettleSentPlaceholder(m, tmpID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func hasMessage(t *testing.T, s *Store, id string) bool {
	t.Helper()
	m, err := s.GetMessageByID(id)
	if err != nil {
		t.Fatal(err)
	}
	return m != nil
}

func TestSettleSentPlaceholderWithoutTmpID(t *testing.T) {
	cases := []struct {
		name                      string
		conv, body, status, media string
		gapMS                     int64
		wantRemoved               bool
	}{
		{"live case", "c1", "hi", "OUTGOING_SENDING", "", 185, true},
		{"scheduled send", "c1", "hi", "OUTGOING_SENT", "", 185, true},
		{"phone clock behind", "c1", "hi", "OUTGOING_SENDING", "", -600, true},
		{"slow phone", "c1", "hi", "OUTGOING_SENDING", "", 90_000, true},
		{"other text", "c1", "bye", "OUTGOING_SENDING", "", 185, false},
		{"other conversation", "c2", "hi", "OUTGOING_SENDING", "", 185, false},
		{"failed send stays", "c1", "hi", "OUTGOING_FAILED:UNKNOWN", "", 185, false},
		{"too early", "c1", "hi", "OUTGOING_SENDING", "", -11_000, false},
		{"too late", "c1", "hi", "OUTGOING_SENDING", "", 121_000, false},
		{"picture is not text", "c1", "hi", "OUTGOING_SENDING", "media", 185, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, repair := range []bool{false, true} {
				s := newTestStore(t)
				putOutgoing(t, s, "tmp_1", tc.conv, tc.body, sentAt, tc.status, tc.media)
				real := putOutgoing(t, s, "189144", "c1", "hi", sentAt+tc.gapMS, "OUTGOING_DELIVERED", "")
				if repair {
					if _, err := s.RepairSentPlaceholders(); err != nil {
						t.Fatal(err)
					}
				} else {
					settle(t, s, real, "")
				}
				if got := !hasMessage(t, s, "tmp_1"); got != tc.wantRemoved {
					t.Errorf("repair=%v: placeholder removed = %v, want %v", repair, got, tc.wantRemoved)
				}
				if !hasMessage(t, s, "189144") {
					t.Errorf("repair=%v: the real message is gone", repair)
				}
			}
		})
	}
}

func TestSettleSentPlaceholderMatchesPictures(t *testing.T) {
	s := newTestStore(t)
	putOutgoing(t, s, "tmp_1", "c1", "", sentAt, "OUTGOING_SENDING", "uploaded")
	real := putOutgoing(t, s, "1", "c1", "", sentAt+500, "OUTGOING_SENT", "renamed")
	if got := settle(t, s, real, ""); got != "tmp_1" {
		t.Fatalf("removed %q, want tmp_1", got)
	}
}

// A status update for the first of two identical texts must not remove the
// second one's placeholder.
func TestSettleSentPlaceholderOncePerMessage(t *testing.T) {
	s := newTestStore(t)
	putOutgoing(t, s, "tmp_1", "c1", "ok", sentAt, "OUTGOING_SENDING", "")
	first := putOutgoing(t, s, "1", "c1", "ok", sentAt+200, "OUTGOING_SENDING", "")
	settle(t, s, first, "")
	putOutgoing(t, s, "tmp_2", "c1", "ok", sentAt+3000, "OUTGOING_SENDING", "")
	if got := settle(t, s, first, ""); got != "" {
		t.Fatalf("a repeated report removed %q", got)
	}
	second := putOutgoing(t, s, "2", "c1", "ok", sentAt+3200, "OUTGOING_SENDING", "")
	if got := settle(t, s, second, ""); got != "tmp_2" {
		t.Fatalf("removed %q, want tmp_2", got)
	}
}

func TestSettleSentPlaceholderPrefersTheNamedID(t *testing.T) {
	s := newTestStore(t)
	putOutgoing(t, s, "tmp_near", "c1", "ok", sentAt+100, "OUTGOING_SENDING", "")
	putOutgoing(t, s, "tmp_named", "c1", "ok", sentAt-5000, "OUTGOING_SENDING", "")
	real := putOutgoing(t, s, "1", "c1", "ok", sentAt+100, "OUTGOING_SENT", "")
	settle(t, s, real, "tmp_named")
	if hasMessage(t, s, "tmp_named") || !hasMessage(t, s, "tmp_near") {
		t.Fatal("the ID the phone named must win over a closer match")
	}
}

func TestRepairSentPlaceholdersUsesEachMessageOnce(t *testing.T) {
	s := newTestStore(t)
	putOutgoing(t, s, "tmp_1", "c1", "ok", sentAt, "OUTGOING_SENDING", "")
	putOutgoing(t, s, "tmp_2", "c1", "ok", sentAt+3000, "OUTGOING_SENDING", "")
	putOutgoing(t, s, "1", "c1", "ok", sentAt+200, "OUTGOING_DELIVERED", "")
	removed, err := s.RepairSentPlaceholders()
	if err != nil || removed != 1 {
		t.Fatalf("removed %d, %v; want 1", removed, err)
	}
	if !hasMessage(t, s, "tmp_2") {
		t.Fatal("the text the phone never reported must stay visible")
	}
}
