package media

import (
	"bytes"
	"context"
	"image/jpeg"
	"image/png"
	"time"

	"github.com/gustavoz65/jarvis-agent/internal/permissions"
	"github.com/gustavoz65/jarvis-agent/internal/tools"
)

// Painter makes a picture from words. shape is square, wide or tall.
type Painter interface {
	Paint(ctx context.Context, prompt, shape string) ([]byte, error)
}

// Generate is the tool over a Painter.
type Generate struct {
	Painter Painter
	Files   Files
}

// Definition implements tools.Tool.
func (*Generate) Definition() tools.Definition {
	return tools.Definition{ID: "image.generate", Effect: permissions.Write, Location: tools.Remote, Concurrency: tools.Scoped, Timeout: 5 * time.Minute,
		Permissions: []string{permissions.MediaUse, permissions.FSWrite},
		Description: "Make a picture from a description and save it in the workspace. Describe the subject, the setting, the light and the style.",
		Parameters: `{"type":"object","additionalProperties":false,"required":["prompt","path"],"properties":{
			"prompt":{"type":"string","minLength":1,"maxLength":4000},
			"path":{"type":"string","description":"Where to save it, ending in .png or .jpg"},
			"shape":{"type":"string","enum":["square","wide","tall"],"description":"Default square"}}}`}
}

// Scope implements tools.Scoper.
func (*Generate) Scope(c tools.Call) tools.Scope { return written(c) }

// Execute implements tools.Tool.
func (g *Generate) Execute(ctx context.Context, c tools.Call) (tools.Result, error) {
	a := struct{ Prompt, Path, Shape string }{Shape: "square"}
	if err := c.Bind(&a); err != nil {
		return tools.Result{}, err
	}
	ext, err := extension(a.Path, []string{"png", "jpg", "jpeg"})
	if err == nil {
		err = leaking(a.Prompt)
	}
	if err != nil {
		return tools.Result{}, err
	}
	raw, err := g.Painter.Paint(ctx, a.Prompt, a.Shape)
	if err != nil {
		if ctx.Err() != nil {
			return tools.Result{}, context.Cause(ctx)
		}
		return tools.Result{}, tools.Failf(tools.KindUnavailable, "the picture was not made: %v", err)
	}
	picture, err := decode(raw) // what arrives is checked before it becomes a file
	if err != nil {
		return tools.Result{}, err
	}
	var out bytes.Buffer
	if ext == "png" {
		err = png.Encode(&out, picture)
	} else {
		err = jpeg.Encode(&out, picture, &jpeg.Options{Quality: 92})
	}
	if err == nil {
		err = g.Files.WriteFile(a.Path, out.Bytes())
	}
	size := picture.Bounds().Size()
	return tools.JSON(map[string]any{"path": a.Path, "width": size.X, "height": size.Y, "bytes": out.Len()}), err
}
