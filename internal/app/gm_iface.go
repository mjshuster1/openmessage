package app

import (
	"go.mau.fi/mautrix-gmessages/pkg/libgm"
	"go.mau.fi/mautrix-gmessages/pkg/libgm/gmproto"

	"github.com/maxghenis/openmessage/internal/client"
)

// GMClient abstracts the libgm methods used by backfill so we can test with
// a mock implementation. The real implementation wraps *libgm.Client.
type GMClient interface {
	ListConversationsWithCursor(count int, folder gmproto.ListConversationsRequest_Folder, cursor *gmproto.Cursor) (*gmproto.ListConversationsResponse, error)
	FetchMessages(conversationID string, count int64, cursor *gmproto.Cursor) (*gmproto.ListMessagesResponse, error)
	GetOrCreateConversation(req *gmproto.GetOrCreateConversationRequest) (*gmproto.GetOrCreateConversationResponse, error)
	ListContacts() (*gmproto.ListContactsResponse, error)
	GetParticipantThumbnail(participantIDs ...string) (*gmproto.GetThumbnailResponse, error)
	GetContactThumbnail(contactIDs ...string) (*gmproto.GetThumbnailResponse, error)
}

// realGMClient wraps *libgm.Client to implement GMClient. It fills the IDs the
// phone leaves out of the top-level fields (see client.FillMessageIDs).
type realGMClient struct {
	gm *libgm.Client
}

func newRealGMClient(gm *libgm.Client) GMClient {
	return &realGMClient{gm: gm}
}

func (r *realGMClient) ListConversationsWithCursor(count int, folder gmproto.ListConversationsRequest_Folder, cursor *gmproto.Cursor) (*gmproto.ListConversationsResponse, error) {
	resp, err := r.gm.ListConversationsWithCursor(count, folder, cursor)
	for _, conv := range resp.GetConversations() {
		client.FillConversationIDs(conv)
	}
	return resp, err
}

func (r *realGMClient) FetchMessages(conversationID string, count int64, cursor *gmproto.Cursor) (*gmproto.ListMessagesResponse, error) {
	resp, err := r.gm.FetchMessages(conversationID, count, cursor)
	for _, msg := range resp.GetMessages() {
		client.FillMessageIDs(msg)
	}
	return resp, err
}

func (r *realGMClient) GetOrCreateConversation(req *gmproto.GetOrCreateConversationRequest) (*gmproto.GetOrCreateConversationResponse, error) {
	resp, err := r.gm.GetOrCreateConversation(req)
	client.FillConversationIDs(resp.GetConversation())
	return resp, err
}

func (r *realGMClient) ListContacts() (*gmproto.ListContactsResponse, error) {
	return r.gm.ListContacts()
}

func (r *realGMClient) GetParticipantThumbnail(participantIDs ...string) (*gmproto.GetThumbnailResponse, error) {
	return r.gm.GetParticipantThumbnail(participantIDs...)
}

func (r *realGMClient) GetContactThumbnail(contactIDs ...string) (*gmproto.GetThumbnailResponse, error) {
	return r.gm.GetContactThumbnail(contactIDs...)
}
