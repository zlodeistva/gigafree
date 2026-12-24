package api

import (
	"context"
	"encoding/base64"
	"regexp"
	"strings"

	"gigafree/internal/openai"
)

// GigaChat returns generated images as a tag in the message content:
//
//	<img src="<file-uuid>" fuse="true"/>
//
// MultiTool replaces every such tag with a markdown data URL so the picture is
// visible inline (see inlineGigachatImages in node-BYLY-YBw.js). GigaProxy does
// the same for non-streamed answers.
var imgTag = regexp.MustCompile(`<img\s+src="([0-9a-fA-F-]+)"\s+fuse="true"\s*/?>`)

func (s *Server) inlineImages(ctx context.Context, resp *openai.ChatResponse) {
	for i := range resp.Choices {
		text, ok := openai.TextContent(resp.Choices[i].Message.Content)
		if !ok || !strings.Contains(text, "<img") {
			continue
		}
		replaced := imgTag.ReplaceAllStringFunc(text, func(tag string) string {
			m := imgTag.FindStringSubmatch(tag)
			if len(m) != 2 {
				return tag
			}
			data, mime, err := s.client.FileContent(ctx, m[1])
			if err != nil || len(data) == 0 {
				s.logger.Printf("chat: cannot inline generated image %s: %v", m[1], err)
				return "\n\n[image generation failed]\n\n"
			}
			if mime == "" {
				mime = "image/jpeg"
			}
			return "\n\n![изображение](data:" + mime + ";base64," +
				base64.StdEncoding.EncodeToString(data) + ")\n\n"
		})
		if replaced != text {
			resp.Choices[i].Message.Content = openai.EncodeString(replaced)
		}
	}
}
