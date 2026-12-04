package client

import (
	"strings"

	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
)

// HasMessageIDs reports whether a message can be stored. Messages are keyed by
// ID, so one without would overwrite every other message without.
func HasMessageIDs(msg *gmproto.Message) bool {
	return strings.TrimSpace(msg.GetMessageID()) != "" && strings.TrimSpace(msg.GetConversationID()) != ""
}
