package tools

import (
	"testing"

	"github.com/maxghenis/openmessage/internal/db"
)

func TestDisplayCountsSeveralAttachments(t *testing.T) {
	for want, extra := range map[string][]string{
		"[image, message_id: m]":                        nil,
		"[3 images, message_id: m]":                     {"image/png", "image/jpeg"},
		"[image and 1 more attachment, message_id: m]":  {"video/mp4"},
		"[image and 2 more attachments, message_id: m]": {"image/png", "video/mp4"},
	} {
		m := &db.Message{MessageID: "m", MediaID: "a", MimeType: "image/jpeg", ExtraMediaTypes: extra}
		if got := formatMessageDisplay(m); got != want {
			t.Errorf("display = %q, want %q", got, want)
		}
	}
}
