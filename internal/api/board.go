package api

import (
	"context"

	"github.com/gustavoz65/jarvis-agent/internal/board"
	"github.com/gustavoz65/jarvis-agent/internal/identity"
)

// Operations of the board group.
const (
	OpCreateCard  Operation = "create_card"
	OpListCards   Operation = "list_cards"
	OpGetCard     Operation = "get_card"
	OpActOnCard   Operation = "act_on_card"
	OpCommentCard Operation = "comment_on_card"
	OpLinkCard    Operation = "link_card"
	OpUnlinkCard  Operation = "unlink_card"
	OpAttachFile  Operation = "attach_card_file"
	OpGetCardFile Operation = "get_card_file"
)

func (s *Service) boardOperations() map[Operation]binding {
	return map[Operation]binding{
		OpCreateCard:  {identity.ScopeAgent, operation(s.createCard)},
		OpListCards:   {identity.ScopeAgent, operation(s.listCards)},
		OpGetCard:     {identity.ScopeAgent, operation(s.getCard)},
		OpActOnCard:   {identity.ScopeAgent, operation(s.actOnCard)},
		OpCommentCard: {identity.ScopeAgent, operation(s.commentCard)},
		OpLinkCard:    {identity.ScopeAgent, operation(s.linkCard)},
		OpUnlinkCard:  {identity.ScopeAgent, operation(s.unlinkCard)},
		OpAttachFile:  {identity.ScopeAgent, operation(s.attachFile)},
		OpGetCardFile: {identity.ScopeAgent, operation(s.getCardFile)},
	}
}

func (s *Service) createCard(ctx context.Context, c identity.Caller, r board.Request) (board.Card, error) {
	return s.Board.Create(ctx, c.User.ID, board.Author{}, r)
}

// CardQuery filters cards.
type CardQuery struct {
	Status   string `query:"status" json:"-"`
	Assignee string `query:"assignee" json:"-"`
	Project  string `query:"project" json:"-"`
	Limit    int    `query:"limit" json:"-"`
}

func (s *Service) listCards(ctx context.Context, c identity.Caller, r CardQuery) (List[board.Card], error) {
	return list(s.Board.List(ctx, c.User.ID, board.Filter{Status: board.Status(r.Status), Assignee: board.Actor(r.Assignee), Project: r.Project, Limit: limitOr(r.Limit, 200, 1000)}))
}

// ByCard names a card by its number.
type ByCard struct {
	Card int `path:"card" json:"-"`
}

func (s *Service) getCard(ctx context.Context, c identity.Caller, r ByCard) (board.Details, error) {
	return s.Board.Show(ctx, c.User.ID, r.Card)
}

// CardActionRequest moves a card.
type CardActionRequest struct {
	ByCard
	board.Action
}

func (s *Service) actOnCard(ctx context.Context, c identity.Caller, r CardActionRequest) (board.Card, error) {
	r.Action.Card = r.ByCard.Card
	return s.Board.Act(ctx, c.User.ID, board.Author{}, r.Action)
}

// CardCommentRequest adds a comment.
type CardCommentRequest struct {
	ByCard
	Text string `json:"text"`
}

func (s *Service) commentCard(ctx context.Context, c identity.Caller, r CardCommentRequest) (Empty, error) {
	return Empty{}, s.Board.Comment(ctx, c.User.ID, board.Author{}, r.Card, r.Text)
}

// CardLinkRequest names a card and one that it waits for.
type CardLinkRequest struct {
	ByCard
	Parent int `path:"parent" json:"-"`
}

func (s *Service) linkCard(ctx context.Context, c identity.Caller, r CardLinkRequest) (board.Card, error) {
	return s.Board.Relate(ctx, c.User.ID, board.Author{}, board.Link{Parent: r.Parent, Child: r.Card}, true)
}

func (s *Service) unlinkCard(ctx context.Context, c identity.Caller, r CardLinkRequest) (board.Card, error) {
	return s.Board.Relate(ctx, c.User.ID, board.Author{}, board.Link{Parent: r.Parent, Child: r.Card}, false)
}

// CardFileRequest uploads a file. JSON carries the content in base64.
type CardFileRequest struct {
	ByCard
	Name    string `json:"name"`
	Content []byte `json:"content"`
}

func (s *Service) attachFile(ctx context.Context, c identity.Caller, r CardFileRequest) (board.File, error) {
	return s.Board.Attach(ctx, c.User.ID, board.Author{}, board.File{Card: r.Card, Name: r.Name, Content: r.Content})
}

// CardFileQuery names a file of a card.
type CardFileQuery struct {
	ByCard
	File int64 `path:"file" json:"-"`
}

// CardFile is a file with its content.
type CardFile struct {
	board.File
	Content []byte `json:"content"`
}

func (s *Service) getCardFile(ctx context.Context, c identity.Caller, r CardFileQuery) (CardFile, error) {
	f, err := s.Board.Store.CardFile(ctx, c.User.ID, r.Card, r.File)
	return CardFile{f, f.Content}, err
}
