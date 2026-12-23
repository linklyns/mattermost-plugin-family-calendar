package main

// A card is a bot post with fields and buttons that is edited in place as people respond.
// The family_cards table remembers which post shows what.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	sq "github.com/Masterminds/squirrel"
	"github.com/mattermost/mattermost/server/public/model"
)

const (
	actionPath = "/actions"
	dialogPath = "/dialog"

	actionSecretKey = "action_secret"

	contextCardID    = "card_id"
	contextAction    = "action"
	contextSignature = "signature"
)

type Card struct {
	ID        string `db:"id"`
	PostID    string `db:"post_id"`
	ChannelID string `db:"channel_id"`
	Kind      string `db:"kind"`
	RefID     string `db:"ref_id"`
}

// CardContent is what a card shows. It is rendered afresh on every change.
type CardContent struct {
	Title   string
	Text    string
	Color   string
	Fields  []CardField
	Buttons []CardButton
	// Sections are further blocks under the card, each with its own buttons.
	Sections []CardContent
}

type CardField struct {
	Title string
	Value string
	Short bool
}

type CardButton struct {
	// ID is sent back when the button is tapped. Letters and digits only.
	ID    string
	Label string
	Style string // "default", "primary", "success", "good", "warning" or "danger"
	// Disabled greys the button out. The server must still refuse what it did.
	Disabled bool
}

// CreateCard posts a new card as the bot and records it.
func (p *Plugin) CreateCard(channelID, kind, refID string, content CardContent) (*Card, error) {
	card := &Card{ID: model.NewId(), ChannelID: channelID, Kind: kind, RefID: refID}

	post := &model.Post{UserId: p.BotId, ChannelId: channelID}
	if err := p.renderCard(post, card, content); err != nil {
		return nil, err
	}
	created, appErr := p.API.CreatePost(post)
	if appErr != nil {
		return nil, fmt.Errorf("can't post the card: %w", appErr)
	}
	card.PostID = created.Id

	now := model.GetMillis()
	query, args, err := sq.Insert("family_cards").
		Columns("id", "post_id", "channel_id", "kind", "ref_id", "created_at", "updated_at").
		Values(card.ID, card.PostID, card.ChannelID, card.Kind, card.RefID, now, now).
		PlaceholderFormat(p.GetDBPlaceholderFormat()).
		ToSql()
	if err == nil {
		_, err = p.DB.Exec(query, args...)
	}
	if err != nil {
		// Without a record its buttons would not work, so take the post back.
		if appErr := p.API.DeletePost(card.PostID); appErr != nil {
			p.API.LogError("can't remove an unrecorded card", "error", appErr.Error())
		}
		return nil, fmt.Errorf("can't record the card: %w", err)
	}
	return card, nil
}

// GetCard returns sql.ErrNoRows if there is no such card.
func (p *Plugin) GetCard(id string) (*Card, error) {
	query, args, err := sq.Select("id", "post_id", "channel_id", "kind", "ref_id").
		From("family_cards").
		Where(sq.Eq{"id": id}).
		PlaceholderFormat(p.GetDBPlaceholderFormat()).
		ToSql()
	if err != nil {
		return nil, err
	}
	var card Card
	if err := p.DB.Get(&card, query, args...); err != nil {
		return nil, err
	}
	return &card, nil
}

// UpdateCard redraws a card in its existing post.
func (p *Plugin) UpdateCard(card *Card, content CardContent) error {
	post, appErr := p.API.GetPost(card.PostID)
	if appErr != nil {
		return fmt.Errorf("can't find the card's post: %w", appErr)
	}
	post = post.Clone()
	if err := p.renderCard(post, card, content); err != nil {
		return err
	}
	if _, appErr := p.API.UpdatePost(post); appErr != nil {
		return fmt.Errorf("can't update the card: %w", appErr)
	}

	query, args, err := sq.Update("family_cards").
		Set("updated_at", model.GetMillis()).
		Where(sq.Eq{"id": card.ID}).
		PlaceholderFormat(p.GetDBPlaceholderFormat()).
		ToSql()
	if err != nil {
		return err
	}
	_, err = p.DB.Exec(query, args...)
	return err
}

// cardByRef finds the card that shows something.
func (p *Plugin) cardByRef(kind, refID string) (*Card, error) {
	query, args, err := sq.Select("id", "post_id", "channel_id", "kind", "ref_id").
		From("family_cards").
		Where(sq.And{sq.Eq{"kind": kind}, sq.Eq{"ref_id": refID}}).
		PlaceholderFormat(p.GetDBPlaceholderFormat()).
		ToSql()
	if err != nil {
		return nil, err
	}
	var card Card
	if err := p.DB.Get(&card, query, args...); err != nil {
		return nil, err
	}
	return &card, nil
}

// removeCard deletes a card and its post.
func (p *Plugin) removeCard(card *Card) error {
	query, args, err := sq.Delete("family_cards").
		Where(sq.Eq{"id": card.ID}).
		PlaceholderFormat(p.GetDBPlaceholderFormat()).
		ToSql()
	if err != nil {
		return err
	}
	if _, err := p.DB.Exec(query, args...); err != nil {
		return err
	}
	if appErr := p.API.DeletePost(card.PostID); appErr != nil {
		return appErr
	}
	return nil
}

func (p *Plugin) renderCard(post *model.Post, card *Card, content CardContent) error {
	attachments := []*model.MessageAttachment{}
	for _, block := range append([]CardContent{content}, content.Sections...) {
		attachment, err := p.renderAttachment(card, block)
		if err != nil {
			return err
		}
		attachments = append(attachments, attachment)
	}
	post.AddProp("attachments", attachments)
	return nil
}

func (p *Plugin) renderAttachment(card *Card, content CardContent) (*model.MessageAttachment, error) {
	attachment := &model.MessageAttachment{
		Fallback: content.Title,
		Title:    content.Title,
		Text:     content.Text,
		Color:    content.Color,
	}
	for _, field := range content.Fields {
		attachment.Fields = append(attachment.Fields, &model.MessageAttachmentField{
			Title: field.Title,
			Value: field.Value,
			Short: model.SlackCompatibleBool(field.Short),
		})
	}
	for _, button := range content.Buttons {
		signature, err := p.sign(contextAction, card.ID, button.ID)
		if err != nil {
			return nil, err
		}
		attachment.Actions = append(attachment.Actions, &model.PostAction{
			Id:       button.ID,
			Name:     button.Label,
			Type:     model.PostActionTypeButton,
			Style:    button.Style,
			Disabled: button.Disabled,
			Integration: &model.PostActionIntegration{
				URL: "/plugins/" + PluginId + actionPath,
				// Mattermost keeps the context on the server; clients never see it.
				Context: map[string]interface{}{
					contextCardID:    card.ID,
					contextAction:    button.ID,
					contextSignature: signature,
				},
			},
		})
	}
	return attachment, nil
}

// sign ties values to this server, so that a request can't name a card, button or user
// that the plugin never offered.
func (p *Plugin) sign(parts ...string) (string, error) {
	secret, err := p.actionSecret()
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(strings.Join(parts, "\x00")))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func (p *Plugin) validSignature(signature string, parts ...string) bool {
	want, err := p.sign(parts...)
	if err != nil {
		p.API.LogError("can't check a signature", "error", err.Error())
		return false
	}
	return hmac.Equal([]byte(signature), []byte(want))
}

// actionSecret is created once and kept in the plugin's key-value store, so that
// buttons on old posts keep working across restarts.
func (p *Plugin) actionSecret() ([]byte, error) {
	p.secretLock.Lock()
	defer p.secretLock.Unlock()
	if p.secret != nil {
		return p.secret, nil
	}

	secret, appErr := p.API.KVGet(actionSecretKey)
	if appErr != nil {
		return nil, appErr
	}
	if secret == nil {
		fresh := make([]byte, 32)
		if _, err := rand.Read(fresh); err != nil {
			return nil, err
		}
		if _, appErr = p.API.KVCompareAndSet(actionSecretKey, nil, fresh); appErr != nil {
			return nil, appErr
		}
		// Another server in a cluster may have written first: use what is stored.
		if secret, appErr = p.API.KVGet(actionSecretKey); appErr != nil {
			return nil, appErr
		}
	}
	if len(secret) == 0 {
		return nil, errors.New("the signing secret is missing")
	}
	p.secret = secret
	return secret, nil
}
