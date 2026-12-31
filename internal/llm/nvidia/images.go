package nvidia

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"

	"github.com/gustavoz65/jarvis-agent/internal/llm"
	"github.com/gustavoz65/jarvis-agent/internal/llm/openaicompat"
)

// DefaultImagesURL is where the hosted models that make pictures are. Their protocol is their own.
const DefaultImagesURL = "https://ai.api.nvidia.com/v1/genai"

// Painter makes pictures with the hosted models of the FLUX family.
type Painter struct {
	c     *openaicompat.Client
	model string
}

// NewPainter builds a painter. Options.Model names the model.
func NewPainter(o openaicompat.Options) *Painter { return &Painter{openaicompat.New(o), o.Model} }

// Paint returns the bytes of a picture. shape is square, wide or tall.
func (p *Painter) Paint(ctx context.Context, prompt, shape string) ([]byte, error) {
	size := map[string][2]int{"wide": {1344, 768}, "tall": {768, 1344}}[shape]
	if size[0] == 0 {
		size = [2]int{1024, 1024}
	}
	var out struct {
		Artifacts []struct {
			Base64 string `json:"base64"`
			Finish string `json:"finishReason"`
		} `json:"artifacts"`
	}
	if err := p.c.Request(ctx, http.MethodPost, "/"+p.model, map[string]any{"prompt": prompt, "width": size[0], "height": size[1]}, &out); err != nil {
		return nil, err
	}
	if len(out.Artifacts) == 0 {
		return nil, errors.New("the answer has no picture")
	}
	if a := out.Artifacts[0]; a.Finish != "" && a.Finish != "SUCCESS" {
		return nil, &llm.Error{Provider: "nvidia", Kind: llm.ErrContentPolicy, Message: fmt.Sprintf("the filter of the service refused this picture (%.100s); it sometimes refuses harmless ones", a.Finish)} // CONTENT_FILTERED
	}
	return base64.StdEncoding.DecodeString(out.Artifacts[0].Base64)
}
