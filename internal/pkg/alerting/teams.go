package alerting

import (
	"context"
	"encoding/json"
	"fmt"
)

// TeamsAlerter sends alerts to Microsoft Teams webhooks.
type TeamsAlerter struct {
	webhookURL string
	additional string
	client     *httpClient
}

// NewTeamsAlerter creates a new TeamsAlerter.
func NewTeamsAlerter(webhookURL, proxyURL, additional string) *TeamsAlerter {
	return &TeamsAlerter{
		webhookURL: webhookURL,
		additional: additional,
		client:     newHTTPClient(proxyURL),
	}
}

type teamsMessage struct {
	Type        string            `json:"type"`
	Attachments []teamsAttachment `json:"attachments"`
}

type teamsAttachment struct {
	ContentType string            `json:"contentType"`
	Content     teamsAdaptiveCard `json:"content"`
}

type teamsAdaptiveCard struct {
	Schema  string             `json:"$schema"`
	Type    string             `json:"type"`
	Version string             `json:"version"`
	Body    []teamsCardElement `json:"body"`
}

type teamsCardElement struct {
	Type  string      `json:"type"`
	Text  string      `json:"text,omitempty"`
	Wrap  bool        `json:"wrap,omitempty"`
	Facts []teamsFact `json:"facts,omitempty"`
}

type teamsFact struct {
	Title string `json:"title"`
	Value string `json:"value"`
}

func (a *TeamsAlerter) Send(ctx context.Context, message AlertMessage) error {
	msg := a.buildMessage(message)

	body, err := json.Marshal(msg)
	if err != nil {
		return fmt.Errorf("marshaling teams message: %w", err)
	}

	return a.client.post(ctx, a.webhookURL, body)
}

func (a *TeamsAlerter) buildMessage(msg AlertMessage) teamsMessage {
	body := []teamsCardElement{{Type: "TextBlock", Text: "Reloader triggered reload", Wrap: true}}
	if a.additional != "" {
		body = append(body, teamsCardElement{Type: "TextBlock", Text: a.additional, Wrap: true})
	}
	body = append(body, teamsCardElement{
		Type: "FactSet",
		Facts: []teamsFact{
			{Title: "Workload", Value: fmt.Sprintf("%s/%s (%s)", msg.WorkloadNamespace, msg.WorkloadName, msg.WorkloadKind)},
			{Title: "Resource", Value: fmt.Sprintf("%s/%s (%s)", msg.ResourceNamespace, msg.ResourceName, msg.ResourceKind)},
			{Title: "Time", Value: msg.Timestamp.Format("2006-01-02 15:04:05 UTC")},
		},
	})

	return teamsMessage{
		Type: "message",
		Attachments: []teamsAttachment{{
			ContentType: "application/vnd.microsoft.card.adaptive",
			Content: teamsAdaptiveCard{
				Schema:  "http://adaptivecards.io/schemas/adaptive-card.json",
				Type:    "AdaptiveCard",
				Version: "1.2",
				Body:    body,
			},
		}},
	}
}
