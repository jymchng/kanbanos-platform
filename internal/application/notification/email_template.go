package notification

import (
	"html"
	"strings"
)

// EmailTemplateData is everything a notification email shows.
type EmailTemplateData struct {
	Title        string
	Body         string
	ResourceType string
	ResourceID   string
}

// RenderedEmail is a ready-to-queue message: one subject and both bodies.
type RenderedEmail struct {
	Subject string
	Text    string
	HTML    string
}

// RenderEmail turns a notification into a simple multipart email. The HTML
// body escapes every interpolated value; the text body stays plain.
func RenderEmail(data EmailTemplateData) RenderedEmail {
	title := strings.TrimSpace(data.Title)
	if title == "" {
		title = "KanbanOS notification"
	}
	body := strings.TrimSpace(data.Body)
	resource := ""
	if data.ResourceType != "" && data.ResourceID != "" {
		resource = data.ResourceType + "/" + data.ResourceID
	}

	var text strings.Builder
	text.WriteString(title)
	text.WriteString("\n")
	if body != "" {
		text.WriteString("\n")
		text.WriteString(body)
		text.WriteString("\n")
	}
	if resource != "" {
		text.WriteString("\nResource: ")
		text.WriteString(resource)
		text.WriteString("\n")
	}
	text.WriteString("\n--\nKanbanOS notifications\n")

	var page strings.Builder
	page.WriteString("<!doctype html>\n<html><body style=\"font-family:system-ui,sans-serif;color:#1f2933;line-height:1.5\">\n")
	page.WriteString("<h2 style=\"margin:0 0 12px\">")
	page.WriteString(html.EscapeString(title))
	page.WriteString("</h2>\n")
	if body != "" {
		page.WriteString("<p style=\"margin:0 0 12px;white-space:pre-wrap\">")
		page.WriteString(html.EscapeString(body))
		page.WriteString("</p>\n")
	}
	if resource != "" {
		page.WriteString("<p style=\"margin:0;color:#52606d;font-size:13px\">Resource: ")
		page.WriteString(html.EscapeString(resource))
		page.WriteString("</p>\n")
	}
	page.WriteString("<hr style=\"border:none;border-top:1px solid #e4e7eb;margin:16px 0\">\n")
	page.WriteString("<p style=\"margin:0;color:#7b8794;font-size:12px\">KanbanOS notifications</p>\n")
	page.WriteString("</body></html>\n")

	return RenderedEmail{Subject: title, Text: text.String(), HTML: page.String()}
}
