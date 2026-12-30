package sources

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"duanjuapp/native/core"
)

type hongguoTestHost struct {
	core.Host
	requests []core.HTTPRequest
	body     string
}

func (h *hongguoTestHost) Reserve(ctx context.Context, address, lane string) (uint64, error) {
	return 1, nil
}

func (h *hongguoTestHost) Retries() int { return 1 }

func (h *hongguoTestHost) Fetch(ctx context.Context, request core.HTTPRequest) (core.HTTPResponse, error) {
	h.requests = append(h.requests, request)
	return core.HTTPResponse{Status: 200, Body: []byte(h.body)}, nil
}

func TestSelectHongguoAppMedia(t *testing.T) {
	var data map[string]any
	raw := `{
		"video_model": {
			"video_duration": "120.5",
			"video_list": [
				{"main_url": "https://v.example.com/low.mp4", "video_meta": {"codec_type": "h264", "definition": "480p", "vheight": 854, "vwidth": 480}},
				{"main_url": "https://v.example.com/bytevc2.mp4", "video_meta": {"codec_type": "bytevc2", "definition": "1080p", "vheight": 1920, "vwidth": 1080}},
				{"main_url": "https://v.example.com/high.mp4", "backup_url": "https://v.example.com/high-bak.mp4", "video_meta": {"codec_type": "h264", "definition": "720p", "vheight": 1280, "vwidth": 720}}
			]
		}
	}`
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		t.Fatal(err)
	}
	model := hongguoAppVideoModel(data)
	media, err := selectHongguoAppMedia(model)
	if err != nil {
		t.Fatalf("select media: %v", err)
	}
	if media.URL != "https://v.example.com/high.mp4" || media.Quality != 720 {
		t.Fatalf("unexpected media: %+v", media)
	}
	if media.Referer != hongguoMediaReferer || media.Duration.Milliseconds() != 120500 {
		t.Fatalf("unexpected referer/duration: %+v", media)
	}
	if len(media.Variants) != 3 {
		t.Fatalf("variants = %d, want 3 (two 720p addresses + one 480p)", len(media.Variants))
	}
	if !hongguoHasMissingUnsupportedQuality(model, media) {
		t.Fatalf("bytevc2 1080p should be reported as missing unsupported quality")
	}
}

func TestHongguoDashOnly(t *testing.T) {
	model := map[string]any{"dynamic_video": map[string]any{"dynamic_video_list": []any{map[string]any{"id": "1"}}}}
	_, err := selectHongguoAppMedia(model)
	if err == nil || !hongguoErrorFlag(err, "dashOnly") || !hongguoErrorFlag(err, "noCompatibleMedia") {
		t.Fatalf("expected dashOnly error, got %v", err)
	}
}

func TestHongguoFallbackAddressAndKey(t *testing.T) {
	if got := hongguoFallbackAddress("https://f.example.com/api?x=1&codec_type=2&y=3", "1"); got != "https://f.example.com/api?x=1&codec_type=1&y=3" {
		t.Fatalf("fallback address = %s", got)
	}
	if got := hongguoFallbackAddress("https://f.example.com/api", "3"); got != "https://f.example.com/api?codec_type=3" {
		t.Fatalf("fallback address append = %s", got)
	}
	key := hongguoFallbackKey("https://f.example.com/api?codec_type=1&t=123&b=2&a=1#frag")
	if key != "https://f.example.com/api?a=1&b=2" {
		t.Fatalf("fallback key = %s", key)
	}
}

func TestHongguoFallbackVariantsDecode(t *testing.T) {
	var seed, encoded string
	raw := `{"key_seed": "__SEED__", "video_list": [{"main_url": "__ENC__", "codec_type": "h264", "definition": "720p", "vwidth": "720", "vheight": "1280"}]}`
	seed, encoded = testDecodeVector(t)
	raw = strings.ReplaceAll(raw, "__SEED__", seed)
	raw = strings.ReplaceAll(raw, "__ENC__", encoded)
	var data map[string]any
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		t.Fatal(err)
	}
	variants, err := hongguoFallbackVariants(data)
	if err != nil {
		t.Fatalf("fallback variants: %v", err)
	}
	media, err := selectHongguoAppMedia(map[string]any{"video_list": variants})
	if err != nil {
		t.Fatalf("select fallback media: %v", err)
	}
	if media.URL != "https://v26-web.douyinvod.com/abc/def?sign=123" || media.Quality != 720 {
		t.Fatalf("unexpected fallback media: %+v", media)
	}
}

func testDecodeVector(t *testing.T) (string, string) {
	t.Helper()
	return "ABEiM0RVZneImaq7zN3u/w==", "qAABANjLdVMvT/2ghUOgQFAok10isoKrirSoNdRMuAzpsb6DOy32xe/SvoLJO9ctHtNtGA=="
}

func TestHongguoPlaybackRequestUsesV5(t *testing.T) {
	host := &hongguoTestHost{body: `{"code":0,"data":{"1004":{"7722811541648591934":{"video_model":{"video_list":[{"main_url":"https://v.example.com/a.mp4","video_meta":{"codec_type":"h264","definition":"720p"}}]}}}}}`}
	client := newHongguoAppClient()
	client.state.Registered = true
	client.state.DeviceID = "1234567890123456789"
	client.state.InstallID = "2234567890123456789"
	provider := &hongguoProvider{host: host, client: client}
	oldRandom := playbackV5Random
	seed := uint32(7)
	playbackV5Random = func(size int) []byte {
		out := make([]byte, size)
		for i := range out {
			seed = seed*1664525 + 1013904223
			out[i] = byte(seed >> 24)
		}
		return out
	}
	defer func() { playbackV5Random = oldRandom }()
	media, err := provider.resolveHongguoAppMedia(context.Background(), "7722811541648591934")
	if err != nil {
		t.Fatalf("resolve media: %v", err)
	}
	if media.URL != "https://v.example.com/a.mp4" || media.Quality != 720 {
		t.Fatalf("unexpected media: %+v", media)
	}
	if len(host.requests) == 0 {
		t.Fatal("no request captured")
	}
	req := host.requests[0]
	if req.Method != "POST" || !strings.HasPrefix(req.URL, hongguoPlaybackBaseURL+hongguoPlayerPath+"?") {
		t.Fatalf("unexpected request: %s %s", req.Method, req.URL)
	}
	for _, name := range []string{"X-Khronos", "X-Helios", "X-Medusa", "X-SS-STUB", "Content-Type", "User-Agent"} {
		if req.Header[name] == "" {
			t.Fatalf("missing header %s", name)
		}
	}
	if !strings.Contains(req.URL, "version_code=74532") || !strings.Contains(req.URL, "channel=vivo_8662_64") {
		t.Fatalf("unexpected query: %s", req.URL)
	}
	sum := md5.Sum(req.Body)
	if req.Header["X-SS-STUB"] != strings.ToUpper(hex.EncodeToString(sum[:])) {
		t.Fatalf("X-SS-STUB mismatch")
	}
	if !strings.Contains(string(req.Body), `"video_platform":1024`) || !strings.Contains(string(req.Body), `"dr_scene":"player"`) {
		t.Fatalf("unexpected body: %s", req.Body)
	}
}
