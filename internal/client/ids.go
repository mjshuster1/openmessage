package client

import (
	"strings"

	"google.golang.org/protobuf/proto"

	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/events"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

// In December 2026 Google Messages stopped filling the top-level ID fields on
// conversations and messages; the same IDs now arrive only in nested fields
// (mautrix/gmessages#186, #192). libgm v0.2611 fills them while decoding. The
// pinned fork predates that, so everything read from libgm passes through here
// first. Delete this file when the fork is upgraded past v0.2611.

// FillConversationIDs copies a conversation's nested IDs into empty top-level
// ones. IDs already present are left alone.
func FillConversationIDs(conv *gmproto.Conversation) {
	if conv == nil {
		return
	}
	if conv.ConversationID == "" {
		conv.ConversationID = conv.GetSomeKindOfGroupID().GetConversationID()
	}
	if conv.LatestMessageID == "" {
		conv.LatestMessageID = conv.GetLatestMessageAnoherID().GetMessageID()
	}
}

// FillMessageIDs is FillConversationIDs for a message.
func FillMessageIDs(msg *gmproto.Message) {
	if msg == nil {
		return
	}
	if msg.MessageID == "" {
		msg.MessageID = msg.GetAnotherMessageID().GetMessageID()
	}
	if msg.ConversationID == "" {
		msg.ConversationID = msg.GetSomeKindOfGroupID().GetConversationID()
	}
}

// NormalizeEvent fills missing IDs on a libgm event and returns the events to
// handle, evt first. There can be more than one: libgm drops repeats by
// (message ID, hash of the whole frame), so in a frame carrying several
// messages with no top-level ID it delivers the first and discards the rest as
// duplicates. Those are recovered from the frame attached to the first.
func NormalizeEvent(evt any) []any {
	out := []any{evt}
	switch e := evt.(type) {
	case *events.ClientReady:
		for _, conv := range e.Conversations {
			FillConversationIDs(conv)
		}
	case *gmproto.Conversation:
		FillConversationIDs(e)
	case *gmproto.TypingData:
		if e != nil && e.ConversationID == "" {
			e.ConversationID = e.GetSomeKindOfGroupID().GetConversationID()
		}
	case *libgm.WrappedMessage:
		if e == nil || e.Message == nil {
			return out
		}
		hadID := e.GetMessageID() != ""
		FillMessageIDs(e.Message)
		if hadID || len(e.Data) == 0 {
			return out
		}
		var frame gmproto.UpdateEvents
		if err := proto.Unmarshal(e.Data, &frame); err != nil {
			return out
		}
		// libgm stops at the second message with no ID, so that one and
		// everything after it was dropped.
		blanks := 0
		for _, msg := range frame.GetMessageEvent().GetData() {
			if msg.GetMessageID() == "" {
				blanks++
			}
			if blanks < 2 {
				continue
			}
			FillMessageIDs(msg)
			out = append(out, &libgm.WrappedMessage{Message: msg, IsOld: e.IsOld, Data: e.Data})
		}
	}
	return out
}

// HasMessageIDs reports whether a message can be stored. Messages are keyed by
// ID, so one without would overwrite every other message without.
func HasMessageIDs(msg *gmproto.Message) bool {
	return strings.TrimSpace(msg.GetMessageID()) != "" && strings.TrimSpace(msg.GetConversationID()) != ""
}
