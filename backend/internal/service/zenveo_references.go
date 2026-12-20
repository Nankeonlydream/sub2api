package service

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/gabriel-vasile/mimetype"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// ErrZenVeoReferenceUpload is returned only before the video creation POST.
var ErrZenVeoReferenceUpload = errors.New("ZenVeo reference upload failed before video submission")

type zenReference struct {
	data      []byte
	mime, ext string
}

func decodeZenReference(field, raw string) (zenReference, error) {
	invalid := fmt.Errorf("invalid ZenVeo %s reference format or content", field)
	if !strings.HasPrefix(raw, "data:") {
		return zenReference{}, invalid
	}
	if field == "images" {
		decoder := &ImageResultUploader{maxDownloadBytes: 25 << 20}
		data, typ, err := decoder.decodeImageDataURL(raw)
		if err != nil || (typ != "image/png" && typ != "image/jpeg" && typ != "image/webp") || detectedImageContentType(data) != typ {
			return zenReference{}, invalid
		}
		return zenReference{data, typ, imageExtension(typ)}, nil
	}
	header, payload, ok := strings.Cut(raw[5:], ",")
	if !ok || len(header) > 64 || len(payload) == 0 || len(payload) > 64<<20 {
		return zenReference{}, invalid
	}
	declared, ok := strings.CutSuffix(strings.ToLower(header), ";base64")
	if !ok {
		return zenReference{}, invalid
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(data) < 12 {
		return zenReference{}, invalid
	}
	detected := mimetype.Detect(data).String()
	canonical := func(typ string) string {
		switch typ {
		case "audio/x-m4a", "audio/m4a", "audio/x-mp4a":
			return "audio/mp4"
		case "audio/x-wav", "audio/wave", "audio/vnd.wave":
			return "audio/wav"
		case "audio/mp3", "audio/x-mpeg":
			return "audio/mpeg"
		case "audio/x-flac":
			return "audio/flac"
		case "audio/x-aac":
			return "audio/aac"
		}
		return typ
	}
	typ := canonical(detected)
	if canonical(declared) != typ || !strings.HasPrefix(typ, strings.TrimSuffix(field, "s")+"/") {
		return zenReference{}, invalid
	}
	ext := map[string]string{"video/mp4": ".mp4", "video/webm": ".webm", "audio/mpeg": ".mp3", "audio/mp4": ".m4a", "audio/aac": ".aac", "audio/flac": ".flac", "audio/ogg": ".ogg", "audio/wav": ".wav"}[typ]
	if ext == "" {
		return zenReference{}, invalid
	}
	return zenReference{data, typ, ext}, nil
}

// Validate every inline file before the first upload. Public URLs pass through
// unchanged. Only upload to the account's media endpoint, never to a client URL.
func (s *OpenAIGatewayService) uploadZenVeoReferences(ctx context.Context, account *Account, base, token string, body []byte) ([]byte, error) {
	type part struct {
		field string
		index int
		zenReference
	}
	var parts []part
	groups := make(map[string][]string)
	var total int
	for _, field := range []string{"images", "videos", "audios"} {
		for i, item := range gjson.GetBytes(body, field).Array() {
			raw := item.String()
			groups[field] = append(groups[field], raw)
			if !strings.HasPrefix(raw, "data:") {
				continue
			}
			file, err := decodeZenReference(field, raw)
			if err != nil {
				return nil, &GrokMediaInputValidationError{Reason: err.Error()}
			}
			total += len(file.data)
			if total > 48<<20 {
				return nil, &GrokMediaInputValidationError{Reason: "ZenVeo inline references exceed 48 MB"}
			}
			parts = append(parts, part{field, i, file})
		}
	}
	if len(parts) == 0 {
		return body, nil
	}
	for _, p := range parts {
		uploaded, err := s.uploadZenVeoReference(ctx, account, base, token, p.mime, p.ext, p.data)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrZenVeoReferenceUpload, err)
		}
		groups[p.field][p.index] = uploaded
	}
	for field, urls := range groups {
		out, err := sjson.SetBytes(body, field, urls)
		if err != nil {
			return nil, err
		}
		body = out
	}
	return body, nil
}
