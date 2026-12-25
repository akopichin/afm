package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type TelegramUser struct {
	ID int64 `json:"id"`
}
type TelegramChat struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}
type TelegramMessage struct {
	MessageID int64        `json:"message_id"`
	From      TelegramUser `json:"from"`
	Chat      TelegramChat `json:"chat"`
	Text      string       `json:"text"`
	// ReplyTo is the message the user answered with a Telegram reply.
	ReplyTo *TelegramMessage `json:"reply_to_message"`
}
type TelegramCallback struct {
	ID      string           `json:"id"`
	From    TelegramUser     `json:"from"`
	Message *TelegramMessage `json:"message"`
	Data    string           `json:"data"`
}
type TelegramUpdate struct {
	UpdateID int64             `json:"update_id"`
	Message  *TelegramMessage  `json:"message"`
	Callback *TelegramCallback `json:"callback_query"`
}

// TelegramError is a request Telegram answered and refused.
type TelegramError struct {
	Code        int
	Description string
}

func (e *TelegramError) Error() string {
	return fmt.Sprintf("Telegram HTTP %d: %s", e.Code, e.Description)
}

// refusedForGood reports a chat or content Telegram will not accept on a retry either, such as a user who blocked the bot.
func refusedForGood(err error) bool {
	var refused *TelegramError
	return errors.As(err, &refused) && (refused.Code == http.StatusBadRequest || refused.Code == http.StatusForbidden)
}

func refusedBecause(err error, reason string) bool {
	var refused *TelegramError
	return errors.As(err, &refused) && strings.Contains(refused.Description, reason)
}

type TelegramTransport struct {
	token  string
	base   string
	client *http.Client
}

func NewTelegramTransport(token string) *TelegramTransport {
	return &TelegramTransport{token: token, base: "https://api.telegram.org", client: &http.Client{Timeout: 40 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (t *TelegramTransport) call(ctx context.Context, method string, payload any, out any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return t.post(ctx, method, "application/json", raw, out)
}
func (t *TelegramTransport) post(ctx context.Context, method, contentType string, raw []byte, out any) error {
	base, err := url.Parse(t.base)
	if err != nil {
		return errors.New("invalid Telegram API base")
	}
	base.Path = "/bot" + t.token + "/" + method
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base.String(), bytes.NewReader(raw))
	if err != nil {
		return errors.New("cannot create Telegram request")
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := t.client.Do(req)
	if err != nil {
		return errors.New("Telegram request failed")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return errors.New("Telegram response failed")
	}
	if resp.StatusCode != http.StatusOK {
		var refusal struct {
			Description string `json:"description"`
		}
		_ = json.Unmarshal(data, &refusal)
		return &TelegramError{Code: resp.StatusCode, Description: refusal.Description}
	}
	var envelope struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil || !envelope.OK {
		return errors.New("invalid Telegram response")
	}
	if out != nil {
		return json.Unmarshal(envelope.Result, out)
	}
	return nil
}
func (t *TelegramTransport) GetUpdates(ctx context.Context, offset int64) ([]TelegramUpdate, error) {
	var updates []TelegramUpdate
	err := t.call(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": 3, "allowed_updates": []string{"message", "callback_query"}}, &updates)
	return updates, err
}

// OutMessage is one message to a chat. Markdown is the text of agents and cards; Text goes out untouched.
type OutMessage struct {
	Text     string
	Markdown bool
	Buttons  [][]TelegramButton
	Document *Document
	Silent   bool
}

// Document is a text file; its message shows Text as the caption.
type Document struct {
	Name    string
	Content string
}

// withFormatting sends the text as HTML and, when Telegram cannot parse it, as it is.
func withFormatting(m OutMessage, send func(text, parseMode string) error) error {
	if !m.Markdown {
		return send(m.Text, "")
	}
	err := send(toHTML(m.Text), "HTML")
	if refusedBecause(err, "can't parse entities") {
		return send(m.Text, "")
	}
	return err
}

// Send returns the ID of the new message, or 0 when Telegram did not name one.
func (t *TelegramTransport) Send(ctx context.Context, chatID int64, m OutMessage) (int64, error) {
	var result json.RawMessage
	err := withFormatting(m, func(text, parseMode string) error {
		if m.Document != nil {
			return t.sendDocument(ctx, chatID, m, text, parseMode, &result)
		}
		body := map[string]any{"chat_id": chatID, "text": text, "link_preview_options": map[string]any{"is_disabled": true}}
		if parseMode != "" {
			body["parse_mode"] = parseMode
		}
		if len(m.Buttons) > 0 {
			body["reply_markup"] = keyboard(m.Buttons)
		}
		if m.Silent {
			body["disable_notification"] = true
		}
		return t.call(ctx, "sendMessage", body, &result)
	})
	if err != nil {
		return 0, err
	}
	var sent TelegramMessage
	_ = json.Unmarshal(result, &sent)
	return sent.MessageID, nil
}
func (t *TelegramTransport) sendDocument(ctx context.Context, chatID int64, m OutMessage, caption, parseMode string, out any) error {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	fields := map[string]string{"chat_id": strconv.FormatInt(chatID, 10), "caption": caption}
	if parseMode != "" {
		fields["parse_mode"] = parseMode
	}
	if m.Silent {
		fields["disable_notification"] = "true"
	}
	if len(m.Buttons) > 0 {
		raw, err := json.Marshal(keyboard(m.Buttons))
		if err != nil {
			return err
		}
		fields["reply_markup"] = string(raw)
	}
	for name, value := range fields {
		if err := form.WriteField(name, value); err != nil {
			return err
		}
	}
	file, err := form.CreateFormFile("document", m.Document.Name)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(file, m.Document.Content); err != nil {
		return err
	}
	if err := form.Close(); err != nil {
		return err
	}
	return t.post(ctx, "sendDocument", form.FormDataContentType(), body.Bytes(), out)
}

// Edit replaces the text and the buttons of a message. Repeating the same content is a success.
func (t *TelegramTransport) Edit(ctx context.Context, chatID, messageID int64, m OutMessage) error {
	err := withFormatting(m, func(text, parseMode string) error {
		body := map[string]any{"chat_id": chatID, "message_id": messageID, "text": text, "reply_markup": keyboard(m.Buttons), "link_preview_options": map[string]any{"is_disabled": true}}
		if parseMode != "" {
			body["parse_mode"] = parseMode
		}
		return t.call(ctx, "editMessageText", body, nil)
	})
	return ignoreUnchanged(err)
}
func (t *TelegramTransport) EditButtons(ctx context.Context, chatID, messageID int64, rows [][]TelegramButton) error {
	return ignoreUnchanged(t.call(ctx, "editMessageReplyMarkup", map[string]any{"chat_id": chatID, "message_id": messageID, "reply_markup": keyboard(rows)}, nil))
}
func ignoreUnchanged(err error) error {
	if refusedBecause(err, "message is not modified") {
		return nil
	}
	return err
}
func keyboard(rows [][]TelegramButton) map[string]any {
	if rows == nil {
		rows = [][]TelegramButton{}
	}
	return map[string]any{"inline_keyboard": rows}
}
func (t *TelegramTransport) Delete(ctx context.Context, chatID, messageID int64) error {
	return t.call(ctx, "deleteMessage", map[string]any{"chat_id": chatID, "message_id": messageID}, nil)
}
func (t *TelegramTransport) Pin(ctx context.Context, chatID, messageID int64) error {
	return t.call(ctx, "pinChatMessage", map[string]any{"chat_id": chatID, "message_id": messageID, "disable_notification": true}, nil)
}
func (t *TelegramTransport) React(ctx context.Context, chatID, messageID int64, emoji string) error {
	return t.call(ctx, "setMessageReaction", map[string]any{"chat_id": chatID, "message_id": messageID, "reaction": []map[string]string{{"type": "emoji", "emoji": emoji}}}, nil)
}

type BotCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}

func (t *TelegramTransport) SetCommands(ctx context.Context, commands []BotCommand) error {
	return t.call(ctx, "setMyCommands", map[string]any{"commands": commands, "scope": map[string]string{"type": "all_private_chats"}}, nil)
}
func (t *TelegramTransport) AnswerCallback(ctx context.Context, id, text string) error {
	return t.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text}, nil)
}

type TelegramButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data"`
}

func ParseAllowedUsers(raw string) (map[int64]bool, error) {
	out := map[int64]bool{}
	for _, s := range strings.Split(raw, ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("invalid Telegram user ID")
		}
		out[id] = true
	}
	if len(out) == 0 {
		return nil, errors.New("TELEGRAM_ALLOWED_USER_IDS is empty")
	}
	return out, nil
}
