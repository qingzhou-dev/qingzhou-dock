package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
)

// Result holds normalized container and stream metadata extracted from ffprobe.
type Result struct {
	Container   string
	DurationSec int
	Bitrate     int64
	Width       int
	Height      int
	VideoCodec  string
	HDRType     string
	Streams     []model.MediaStream
}

// Prober extracts technical media information from a path or URL.
type Prober interface {
	Available() bool
	Probe(ctx context.Context, input string) (*Result, error)
}

// FFProbe invokes the ffprobe CLI binary.
type FFProbe struct {
	BinPath string
	Timeout time.Duration
}

// NewFFProbe creates a new FFProbe runner.
func NewFFProbe(binPath string) *FFProbe {
	if strings.TrimSpace(binPath) == "" {
		binPath = "ffprobe"
	}
	return &FFProbe{
		BinPath: binPath,
		Timeout: 30 * time.Second,
	}
}

func (f *FFProbe) Available() bool {
	_, err := exec.LookPath(f.BinPath)
	return err == nil
}

func (f *FFProbe) Probe(ctx context.Context, input string) (*Result, error) {
	ctx, cancel := context.WithTimeout(ctx, f.Timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, f.BinPath,
		"-v", "quiet",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		input,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffprobe %q failed: %w (%s)", input, err, strings.TrimSpace(stderr.String()))
	}
	return ParseOutput(stdout.Bytes())
}

type ffprobeJSON struct {
	Format struct {
		FormatName string `json:"format_name"`
		Duration   string `json:"duration"`
		BitRate    string `json:"bit_rate"`
	} `json:"format"`
	Streams []struct {
		Index         int               `json:"index"`
		CodecName     string            `json:"codec_name"`
		CodecTagStr   string            `json:"codec_tag_string"`
		CodecType     string            `json:"codec_type"`
		Width         int               `json:"width"`
		Height        int               `json:"height"`
		Channels      int               `json:"channels"`
		ColorTransfer string            `json:"color_transfer"`
		ColorSpace    string            `json:"color_space"`
		ColorPrimary  string            `json:"color_primaries"`
		Tags          map[string]string `json:"tags"`
		Disposition   struct {
			Default int `json:"default"`
		} `json:"disposition"`
		SideDataList []struct {
			SideDataType string `json:"side_data_type"`
		} `json:"side_data_list"`
	} `json:"streams"`
}

// ParseOutput parses raw ffprobe JSON into a normalized Result.
func ParseOutput(raw []byte) (*Result, error) {
	var parsed ffprobeJSON
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("decode ffprobe json: %w", err)
	}

	res := &Result{
		Container: normalizeContainer(parsed.Format.FormatName),
	}
	if d, err := strconv.ParseFloat(parsed.Format.Duration, 64); err == nil && d > 0 {
		res.DurationSec = int(d + 0.5)
	}
	if br, err := strconv.ParseInt(parsed.Format.BitRate, 10, 64); err == nil && br > 0 {
		res.Bitrate = br
	}

	primaryVideoSet := false
	for _, s := range parsed.Streams {
		var st model.StreamType
		switch s.CodecType {
		case "video":
			st = model.StreamVideo
		case "audio":
			st = model.StreamAudio
		case "subtitle":
			st = model.StreamSubtitle
		default:
			continue
		}

		lang := tagLookup(s.Tags, "language", "LANGUAGE")
		title := tagLookup(s.Tags, "title", "TITLE")

		res.Streams = append(res.Streams, model.MediaStream{
			StreamIndex: s.Index,
			StreamType:  st,
			Codec:       s.CodecName,
			Language:    strings.ToLower(lang),
			Title:       title,
			Channels:    s.Channels,
			IsDefault:   s.Disposition.Default == 1,
			IsExternal:  false,
		})

		if st == model.StreamVideo && !primaryVideoSet && s.Width > 0 && s.Height > 0 {
			primaryVideoSet = true
			res.Width = s.Width
			res.Height = s.Height
			res.VideoCodec = s.CodecName
			res.HDRType = detectHDR(s.CodecTagStr, s.ColorTransfer, s.ColorPrimary, s.SideDataList)
		}
	}

	return res, nil
}

func detectHDR(codecTag, transfer, primaries string, sideData []struct {
	SideDataType string `json:"side_data_type"`
}) string {
	for _, sd := range sideData {
		lower := strings.ToLower(sd.SideDataType)
		if strings.Contains(lower, "dovi") || strings.Contains(lower, "dolby vision") {
			return "Dolby Vision"
		}
		if strings.Contains(lower, "hdr10+") || strings.Contains(lower, "2094") {
			return "HDR10+"
		}
	}
	tagLower := strings.ToLower(codecTag)
	if strings.HasPrefix(tagLower, "dvhe") || strings.HasPrefix(tagLower, "dvh1") {
		return "Dolby Vision"
	}
	switch strings.ToLower(transfer) {
	case "smpte2084":
		if strings.Contains(strings.ToLower(primaries), "2020") {
			return "HDR10"
		}
		return "HDR"
	case "arib-std-b67":
		return "HLG"
	}
	return "SDR"
}

func normalizeContainer(raw string) string {
	if raw == "" {
		return ""
	}
	parts := strings.Split(raw, ",")
	return strings.TrimSpace(parts[0])
}

func tagLookup(tags map[string]string, keys ...string) string {
	for _, k := range keys {
		if v, ok := tags[k]; ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
