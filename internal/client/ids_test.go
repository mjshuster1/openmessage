package client

import (
	"testing"

	"github.com/rs/zerolog"
	"google.golang.org/protobuf/proto"

	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/events"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"

	"github.com/maxghenis/openmessage/internal/db"
)

// nestedMsg is a message as the phone has sent it since December 2026: IDs only
// in the nested fields.
func nestedMsg(id, conv, body string) *gmproto.Message {
	return &gmproto.Message{
		AnotherMessageID:  &gmproto.AnotherMessageID{MessageID: id},
		SomeKindOfGroupID: &gmproto.SomeKindOfGroupID{ConversationID: conv},
		Timestamp:         1_000_000,
		MessageInfo: []*gmproto.MessageInfo{{
			Data: &gmproto.MessageInfo_MessageContent{MessageContent: &gmproto.MessageContent{Content: body}},
		}},
	}
}

func frameOf(t *testing.T, msgs ...*gmproto.Message) []byte {
	t.Helper()
	data, err := proto.Marshal(&gmproto.UpdateEvents{Event: &gmproto.UpdateEvents_MessageEvent{
		MessageEvent: &gmproto.MessageEvent{Data: msgs},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestNormalizeEventStoresNestedIDMessagesSeparately(t *testing.T) {
	store, err := db.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	h := &EventHandler{Store: store, Logger: zerolog.Nop()}
	for _, m := range []*gmproto.Message{nestedMsg("1", "c1", "one"), nestedMsg("2", "c2", "two")} {
		for _, e := range NormalizeEvent(&libgm.WrappedMessage{Message: m, Data: frameOf(t, m)}) {
			h.Handle(e)
		}
	}
	for conv, want := range map[string]string{"c1": "one", "c2": "two"} {
		got, err := store.GetMessagesByConversation(conv, 10)
		if err != nil || len(got) != 1 || got[0].Body != want {
			t.Fatalf("%s: got %+v, err %v; want one message %q", conv, got, err, want)
		}
	}
}

func TestNormalizeEventRecoversMessagesLibgmDropped(t *testing.T) {
	withID := func(id string) *gmproto.Message { return &gmproto.Message{MessageID: id, ConversationID: "c"} }
	cases := []struct {
		name  string
		frame []*gmproto.Message
		event int // the message libgm delivered
		want  []string
	}{
		{"single", []*gmproto.Message{nestedMsg("1", "c", "a")}, 0, []string{"1"}},
		{"several", []*gmproto.Message{nestedMsg("1", "c", "a"), nestedMsg("2", "c", "b"), nestedMsg("3", "c", "c")}, 0, []string{"1", "2", "3"}},
		{"IDs before the drop are libgm's", []*gmproto.Message{nestedMsg("1", "c", "a"), withID("2"), nestedMsg("3", "c", "c"), withID("4")}, 0, []string{"1", "3", "4"}},
		{"event with an ID adds nothing", []*gmproto.Message{withID("1"), nestedMsg("2", "c", "b"), nestedMsg("3", "c", "c")}, 0, []string{"1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := frameOf(t, tc.frame...)
			var got []string
			for _, e := range NormalizeEvent(&libgm.WrappedMessage{Message: tc.frame[tc.event], Data: data, IsOld: true}) {
				m := e.(*libgm.WrappedMessage)
				if !m.IsOld {
					t.Error("IsOld not carried over")
				}
				got = append(got, m.GetMessageID())
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestNormalizeEventFillsConversations(t *testing.T) {
	group := &gmproto.SomeKindOfGroupID{ConversationID: "nested"}
	blank := &gmproto.Conversation{SomeKindOfGroupID: group}
	kept := &gmproto.Conversation{ConversationID: "top", SomeKindOfGroupID: group}
	NormalizeEvent(&events.ClientReady{Conversations: []*gmproto.Conversation{blank, kept}})
	if blank.ConversationID != "nested" || kept.ConversationID != "top" {
		t.Fatalf("got %q and %q", blank.ConversationID, kept.ConversationID)
	}
	typing := &gmproto.TypingData{SomeKindOfGroupID: group}
	NormalizeEvent(typing)
	if typing.ConversationID != "nested" {
		t.Fatalf("typing: got %q", typing.ConversationID)
	}
}

func TestHandlerSkipsRowsWithNoID(t *testing.T) {
	store, err := db.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	h := &EventHandler{Store: store, Logger: zerolog.Nop()}
	h.Handle(&libgm.WrappedMessage{Message: nestedMsg("", "", "lost")})
	h.Handle(&gmproto.Conversation{Name: "lost"})
	if n, err := store.MessageCount("sms"); err != nil || n != 0 {
		t.Fatalf("stored %d messages, err %v", n, err)
	}
	if convs, err := store.ListConversations(10); err != nil || len(convs) != 0 {
		t.Fatalf("stored %d conversations, err %v", len(convs), err)
	}
}
