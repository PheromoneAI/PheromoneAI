package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// einoLLM adapts an eino model.BaseChatModel to the ExtractorLLM interface. It
// sends the extraction prompt as a single user message and parses the JSON
// response. A non-JSON response (the LLM added prose) is treated as a parse
// failure → the extractor skips the member.
type einoLLM struct {
	cm model.BaseChatModel
}

// NewEinoExtractorLLM wraps an eino chat model for memory extraction. The
// worker builds this from LoadEinoModel (the agent's own model, or the
// configured extraction_model).
func NewEinoExtractorLLM(cm model.BaseChatModel) ExtractorLLM {
	return &einoLLM{cm: cm}
}

// Extract calls the eino model and parses the strict-JSON response.
func (l *einoLLM) Extract(ctx context.Context, prompt string) (*ExtractionResult, error) {
	resp, err := l.cm.Generate(ctx, []*schema.Message{
		{Role: schema.User, Content: prompt},
	})
	if err != nil {
		return nil, fmt.Errorf("extraction llm generate: %w", err)
	}
	if resp == nil {
		return nil, fmt.Errorf("extraction llm returned nil message")
	}
	return parseExtractionJSON(resp.Content)
}

// parseExtractionJSON extracts the JSON object from the LLM response. It tolerates
// a leading/trailing code fence (```json ... ```) that models often add despite
// the "JSON only" instruction, but rejects responses with no JSON object.
func parseExtractionJSON(content string) (*ExtractionResult, error) {
	body := strings.TrimSpace(content)
	// Strip a ```json ... ``` fence if present.
	if strings.HasPrefix(body, "```") {
		body = strings.TrimPrefix(body, "```json")
		body = strings.TrimPrefix(body, "```")
		body = strings.TrimSuffix(body, "```")
		body = strings.TrimSpace(body)
	}
	start := strings.Index(body, "{")
	end := strings.LastIndex(body, "}")
	if start < 0 || end < 0 || end <= start {
		return nil, fmt.Errorf("no JSON object in extraction response")
	}
	var r ExtractionResult
	if err := json.Unmarshal([]byte(body[start:end+1]), &r); err != nil {
		return nil, fmt.Errorf("parse extraction json: %w", err)
	}
	return &r, nil
}
