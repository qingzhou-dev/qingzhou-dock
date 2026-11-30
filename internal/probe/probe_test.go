package probe

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/qingzhou-dev/qingzhou-dock/internal/model"
)

func TestParseOutputAndFakeFFProbe(t *testing.T) {
	sampleJSON := `{
		"format": {
			"format_name": "matroska,webm",
			"duration": "7204.450000",
			"bit_rate": "25400000"
		},
		"streams": [
			{
				"index": 0,
				"codec_name": "hevc",
				"codec_tag_string": "[0][0][0][0]",
				"codec_type": "video",
				"width": 3840,
				"height": 2160,
				"color_transfer": "smpte2084",
				"color_primaries": "bt2020",
				"disposition": {"default": 1},
				"side_data_list": [{"side_data_type": "DOVI configuration record"}]
			},
			{
				"index": 1,
				"codec_name": "truehd",
				"codec_type": "audio",
				"channels": 8,
				"tags": {"language": "eng", "title": "TrueHD Atmos 7.1"},
				"disposition": {"default": 1}
			},
			{
				"index": 2,
				"codec_name": "ass",
				"codec_type": "subtitle",
				"tags": {"language": "chi", "title": "简体特效"}
			}
		]
	}`

	res, err := ParseOutput([]byte(sampleJSON))
	if err != nil {
		t.Fatalf("ParseOutput: %v", err)
	}
	if res.Container != "matroska" || res.DurationSec != 7204 || res.Width != 3840 || res.Height != 2160 {
		t.Fatalf("unexpected basic fields: %+v", res)
	}
	if res.HDRType != "Dolby Vision" {
		t.Fatalf("expected Dolby Vision, got %q", res.HDRType)
	}
	if len(res.Streams) != 3 {
		t.Fatalf("expected 3 streams, got %d", len(res.Streams))
	}
	if res.Streams[1].StreamType != model.StreamAudio || res.Streams[1].Channels != 8 {
		t.Fatalf("unexpected audio stream: %+v", res.Streams[1])
	}
	if res.Streams[2].StreamType != model.StreamSubtitle || res.Streams[2].Language != "chi" {
		t.Fatalf("unexpected subtitle stream: %+v", res.Streams[2])
	}

	// Verify FFProbe execution using a fake executable script
	binDir := t.TempDir()
	fakeBin := filepath.Join(binDir, "ffprobe")
	script := "#!/bin/sh\ncat <<'EOF'\n" + sampleJSON + "\nEOF\n"
	if err := os.WriteFile(fakeBin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := NewFFProbe(fakeBin)
	if !runner.Available() {
		t.Fatalf("expected fake ffprobe to be available")
	}
	got, err := runner.Probe(context.Background(), "/tmp/fake.mkv")
	if err != nil {
		t.Fatalf("runner.Probe: %v", err)
	}
	if got.VideoCodec != "hevc" || got.HDRType != "Dolby Vision" {
		t.Fatalf("unexpected probe result: %+v", got)
	}
}
