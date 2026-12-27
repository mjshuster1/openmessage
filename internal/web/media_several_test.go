package web

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"
	"go.mau.fi/util/exhttp"

	"github.com/maxghenis/openmessage/internal/client"
	"github.com/maxghenis/openmessage/internal/db"
)

func TestAPIMediaServesEachAttachmentOfAMessage(t *testing.T) {
	store, err := db.New(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	key := hex.EncodeToString(bytes.Repeat([]byte{0x11}, 32))
	if err := store.UpsertMessage(&db.Message{
		MessageID: "m1", ConversationID: "c1", TimestampMS: 1, SourcePlatform: "sms",
		MediaID: "media-first", MimeType: "image/png", DecryptionKey: key,
		ExtraMedia: []db.ExtraMedia{{MediaID: "media-second", MimeType: "image/jpeg", DecryptionKey: key}},
	}); err != nil {
		t.Fatal(err)
	}

	var asked string // what Google was asked for, in decoded header form
	auth := libgm.NewAuthData()
	auth.TachyonAuthToken = []byte("test-token")
	auth.Browser, auth.Mobile = &gmproto.Device{SourceID: "browser"}, &gmproto.Device{SourceID: "mobile"}
	gmCli := libgm.NewClient(auth, nil, zerolog.Nop(), exhttp.ClientSettings{
		TransportOverride: func(exhttp.ClientSettings) http.RoundTripper {
			return webRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				for _, values := range req.Header {
					if raw, err := base64.StdEncoding.DecodeString(values[0]); err == nil {
						asked += string(raw)
					}
				}
				return nil, errors.New("stop here")
			})
		},
	})
	t.Cleanup(gmCli.Disconnect)
	handler := APIHandlerWithOptions(store, &client.Client{GM: gmCli, Logger: zerolog.Nop()}, zerolog.Nop(), nil, APIOptions{})

	for query, want := range map[string]string{"": "media-first", "?n=1": "media-first", "?n=2": "media-second", "?n=3": "", "?n=0": "", "?n=x": ""} {
		asked = ""
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7007/api/media/m1"+query, nil)
		req.RemoteAddr = "127.0.0.1:12345"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if want == "" {
			if rec.Code != http.StatusNotFound || asked != "" {
				t.Errorf("%q: status %d, asked %q; want 404 and no request", query, rec.Code, asked)
			}
		} else if !strings.Contains(asked, want) {
			t.Errorf("%q: asked Google for %q, want %s", query, asked, want)
		}
	}
}
