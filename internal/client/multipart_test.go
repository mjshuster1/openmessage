package client

import (
	"testing"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"

	"github.com/maxghenis/openmessage/internal/db"
)

func textPart(text string) *gmproto.MessageInfo {
	return &gmproto.MessageInfo{Data: &gmproto.MessageInfo_MessageContent{MessageContent: &gmproto.MessageContent{Content: text}}}
}

func mediaPart(id, mime string, key byte) *gmproto.MessageInfo {
	return &gmproto.MessageInfo{Data: &gmproto.MessageInfo_MediaContent{MediaContent: &gmproto.MediaContent{MediaID: id, MimeType: mime, DecryptionKey: []byte{key}}}}
}

func TestMessageWithSeveralPartsKeepsThemAll(t *testing.T) {
	store, err := db.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	h := &EventHandler{Store: store, Logger: zerolog.Nop()}
	send := func(parts ...*gmproto.MessageInfo) *db.Message {
		t.Helper()
		h.Handle(&libgm.WrappedMessage{Message: &gmproto.Message{
			MessageID: "m1", ConversationID: "c1", Timestamp: time.Now().UnixMicro(), MessageInfo: parts,
		}})
		got, err := store.GetMessageByID("m1")
		if err != nil || got == nil {
			t.Fatalf("message = %v, err %v", got, err)
		}
		return got
	}

	// Google names the second picture first.
	got := send(textPart("one"), mediaPart("", "image/jpeg", 1), mediaPart("b", "image/png", 2), textPart("two"))
	if got.Body != "one\ntwo" || got.MediaID != "b" || len(got.ExtraMedia) != 0 {
		t.Fatalf("partly named = %+v", got)
	}
	send(textPart("one"), mediaPart("a", "image/jpeg", 1), mediaPart("b", "image/png", 2), mediaPart("c", "video/mp4", 3), textPart("two"))
	got = send() // a status update carries no parts and must not wipe them
	want := []db.ExtraMedia{{MediaID: "b", MimeType: "image/png", DecryptionKey: "02"}, {MediaID: "c", MimeType: "video/mp4", DecryptionKey: "03"}}
	if got.MediaID != "a" || got.DecryptionKey != "01" || len(got.ExtraMedia) != 2 || got.ExtraMedia[0] != want[0] || got.ExtraMedia[1] != want[1] {
		t.Fatalf("stored = %+v", got)
	}
	if len(got.ExtraMediaTypes) != 2 || got.ExtraMediaTypes[1] != "video/mp4" {
		t.Fatalf("types = %v", got.ExtraMediaTypes)
	}
}
