package whatsapp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/profause/kupapaybot/pkg/config"
	"github.com/profause/kupapaybot/pkg/httpclient"
	"github.com/profause/kupapaybot/pkg/logger"
	"go.uber.org/fx"
)

// maxButtons is the Cloud API ceiling for reply buttons.
const maxButtons = 3

// maxButtonTitle is the Cloud API ceiling for a reply button title.
const maxButtonTitle = 20

// maxListRows is the Cloud API ceiling for an interactive list.
const maxListRows = 10

// maxRowTitle is the Cloud API ceiling for a list row title.
const maxRowTitle = 24

// Template is a pre-approved message used to reach a customer outside the
// 24-hour service window. Meta rejects free-form text there, so anything
// proactive (transfer status changes) must go through a template.
type Template struct {
	Name     string
	Language string
	Params   []string
}

// GraphSender is the Meta WhatsApp Cloud API client. It is deliberately the
// only place that knows the Graph wire format.
type GraphSender struct {
	http          *httpclient.Client
	phoneNumberID string
	accessToken   string
	version       string
	log           *logger.Logger
}

type SenderParams struct {
	fx.In

	Config *config.Config
	Logger *logger.Logger
}

func NewSender(p SenderParams) (*GraphSender, error) {
	if p.Config == nil {
		return nil, fmt.Errorf("config is required")
	}
	if strings.TrimSpace(p.Config.WhatsApp.AccessToken) == "" || strings.TrimSpace(p.Config.WhatsApp.PhoneNumberID) == "" {
		return nil, fmt.Errorf("whatsapp access token and phone number id are required")
	}
	if p.Logger == nil {
		p.Logger = logger.NewNop()
	}

	client, err := httpclient.New(
		httpclient.WithBaseURL(strings.TrimRight(p.Config.WhatsApp.BaseURL, "/")),
		httpclient.WithTimeout(time.Duration(p.Config.WhatsApp.SendTimeout)*time.Second),
		httpclient.WithUserAgent("kupapaybot/1.0"),
	)
	if err != nil {
		return nil, fmt.Errorf("init whatsapp client: %w", err)
	}

	return &GraphSender{
		http:          client,
		phoneNumberID: p.Config.WhatsApp.PhoneNumberID,
		accessToken:   p.Config.WhatsApp.AccessToken,
		version:       p.Config.WhatsApp.APIVersion,
		log:           p.Logger,
	}, nil
}

func (s *GraphSender) Send(ctx context.Context, waID string, message Message) error {
	payload, err := messagePayload(waID, message)
	if err != nil {
		return err
	}
	return s.post(ctx, payload)
}

func (s *GraphSender) SendTemplate(ctx context.Context, waID string, template Template) error {
	language := strings.TrimSpace(template.Language)
	if language == "" {
		language = "en"
	}

	parameters := make([]map[string]string, 0, len(template.Params))
	for _, param := range template.Params {
		parameters = append(parameters, map[string]string{"type": "text", "text": param})
	}

	components := make([]map[string]any, 0, 1)
	if len(parameters) > 0 {
		components = append(components, map[string]any{
			"type":       "body",
			"parameters": parameters,
		})
	}

	payload := map[string]any{
		"messaging_product": "whatsapp",
		"recipient_type":    "individual",
		"to":                waID,
		"type":              "template",
		"template": map[string]any{
			"name":       template.Name,
			"language":   map[string]string{"code": language},
			"components": components,
		},
	}
	return s.post(ctx, payload)
}

func (s *GraphSender) post(ctx context.Context, payload map[string]any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode whatsapp payload: %w", err)
	}

	path := fmt.Sprintf("/%s/%s/messages", s.version, s.phoneNumberID)
	resp, err := s.http.Post(ctx, path,
		httpclient.Body(raw),
		httpclient.Header("Content-Type", "application/json"),
		httpclient.Header("Authorization", "Bearer "+s.accessToken),
	)
	if err != nil {
		return fmt.Errorf("send whatsapp message: %w", err)
	}
	if !resp.IsSuccess() {
		s.log.Errorw("whatsapp send rejected",
			"status", resp.StatusCode,
			"body", string(resp.Body),
		)
		return fmt.Errorf("send whatsapp message: status %d", resp.StatusCode)
	}
	return nil
}

func messagePayload(waID string, message Message) (map[string]any, error) {
	if strings.TrimSpace(waID) == "" {
		return nil, fmt.Errorf("whatsapp recipient is required")
	}
	body := strings.TrimSpace(message.Body)
	if body == "" {
		return nil, fmt.Errorf("whatsapp message body is required")
	}

	payload := map[string]any{
		"messaging_product": "whatsapp",
		"recipient_type":    "individual",
		"to":                waID,
	}

	buttons := sanitizeButtons(message.Buttons)
	if len(buttons) == 0 {
		sections := sanitizeSections(message.Sections)
		if len(sections) > 0 {
			payload["type"] = "interactive"
			payload["interactive"] = map[string]any{
				"type": "list",
				"body": map[string]string{"text": body},
				"action": map[string]any{
					"button":   "Choose",
					"sections": sections,
				},
			}
			return payload, nil
		}

		payload["type"] = "text"
		payload["text"] = map[string]any{
			"preview_url": false,
			"body":        body,
		}
		return payload, nil
	}

	payload["type"] = "interactive"
	payload["interactive"] = map[string]any{
		"type": "button",
		"body": map[string]string{"text": body},
		"action": map[string]any{
			"buttons": buttons,
		},
	}
	return payload, nil
}

func sanitizeButtons(buttons []Button) []map[string]any {
	out := make([]map[string]any, 0, min(len(buttons), maxButtons))
	for _, button := range buttons {
		id := strings.TrimSpace(button.ID)
		title := strings.TrimSpace(button.Title)
		if id == "" || title == "" {
			continue
		}
		if len(title) > maxButtonTitle {
			title = title[:maxButtonTitle]
		}
		out = append(out, map[string]any{
			"type": "reply",
			"reply": map[string]string{
				"id":    id,
				"title": title,
			},
		})
		if len(out) == maxButtons {
			break
		}
	}
	return out
}

func sanitizeSections(sections []Section) []map[string]any {
	out := make([]map[string]any, 0, len(sections))
	rows := 0
	for _, section := range sections {
		title := strings.TrimSpace(section.Title)
		batch := make([]map[string]string, 0, len(section.Rows))
		for _, row := range section.Rows {
			id := strings.TrimSpace(row.ID)
			rowTitle := strings.TrimSpace(row.Title)
			if id == "" || rowTitle == "" {
				continue
			}
			if len(rowTitle) > maxRowTitle {
				rowTitle = rowTitle[:maxRowTitle]
			}
			batch = append(batch, map[string]string{"id": id, "title": rowTitle})
			rows++
			if rows == maxListRows {
				break
			}
		}
		if len(batch) == 0 {
			continue
		}
		entry := map[string]any{"rows": batch}
		if title != "" {
			entry["title"] = title
		}
		out = append(out, entry)
		if rows == maxListRows {
			break
		}
	}
	return out
}
