package sources

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"duanjuapp/native/core"
)

const (
	hongguoPlaybackBaseURL       = "https://api5-normal-sinfonlinea.fqnovel.com"
	hongguoPlaybackVersionCode   = "74532"
	hongguoPlaybackVersionName   = "7.4.5.32"
	hongguoPlaybackUserAgent     = "com.phoenix.read/74532 (Linux; U; Android 12; zh_CN_#Hans; PGT-AN10; Build/V417IR;tt-ok/3.12.13.20)"
	hongguoMediaReferer          = "https://novel.snssdk.com/"
	hongguoPlayerPath            = "/novel/player/multi_video_model/player/v1"
	hongguoVideoTabPath          = "/reading/bookapi/video_tab/multi_video_model/v1/"
	hongguoPlaybackTimeout       = 45 * time.Second
	hongguoPlaybackRequestBudget = 20 * time.Second
)

var (
	hongguoPlayURLPattern = regexp.MustCompile(`^https?://\S+$`)
	hongguoPlayURLSalts   = []string{"4dd4c2e6b83162090e52b3c7a6733ba41cb2462b829ab58a196b39db57177524f49baf7f08e8d68d26a72e37c1a95a2f1f05a51892aef2949732b62a38aadd58"}
	hongguoCodecTypes     = []string{"1", "3"}
)

type hongguoMediaError struct {
	message            string
	noCompatibleMedia  bool
	dashOnly           bool
	missingEpisode     bool
	unsupportedPlayURL bool
	timeout            bool
}

func (e *hongguoMediaError) Error() string { return e.message }

func hongguoErrorFlag(err error, flag string) bool {
	var target *hongguoMediaError
	if !errors.As(err, &target) {
		return false
	}
	switch flag {
	case "noCompatibleMedia":
		return target.noCompatibleMedia
	case "dashOnly":
		return target.dashOnly
	case "missingEpisode":
		return target.missingEpisode
	case "unsupportedPlayUrl":
		return target.unsupportedPlayURL
	case "timeout":
		return target.timeout
	}
	return false
}

type hongguoFallbackCache struct {
	err               error
	noCompatibleMedia bool
}

type hongguoPlaybackBudget struct {
	deadline  time.Time
	fallbacks map[string]hongguoFallbackCache
}

func newHongguoPlaybackBudget() *hongguoPlaybackBudget {
	return &hongguoPlaybackBudget{deadline: time.Now().Add(hongguoPlaybackTimeout), fallbacks: map[string]hongguoFallbackCache{}}
}

func (budget *hongguoPlaybackBudget) remaining() time.Duration {
	if budget == nil || budget.deadline.IsZero() {
		return time.Duration(1<<62 - 1)
	}
	return time.Until(budget.deadline)
}

func (p *hongguoProvider) resolveHongguoAppMedia(ctx context.Context, videoID string) (core.ProviderMedia, error) {
	if !hongguoNumericID.MatchString(videoID) {
		return core.ProviderMedia{}, errors.New("红果视频 ID 无效")
	}
	budget := newHongguoPlaybackBudget()
	var lastErr error
	for _, helper := range []bool{false, true} {
		media, err := fetchHongguoAppMedia(ctx, p, videoID, helper, budget)
		if err == nil {
			return media, nil
		}
		if !hongguoErrorFlag(err, "noCompatibleMedia") || hongguoErrorFlag(err, "dashOnly") || budget.remaining() <= 0 {
			return core.ProviderMedia{}, err
		}
		lastErr = err
	}
	return core.ProviderMedia{}, lastErr
}

func fetchHongguoAppMedia(ctx context.Context, p *hongguoProvider, videoID string, helper bool, budget *hongguoPlaybackBudget) (core.ProviderMedia, error) {
	player, playerErr := fetchHongguoPlayerMedia(ctx, p, videoID, helper, budget)
	if playerErr == nil {
		return player, nil
	}
	if budget.remaining() <= 0 {
		return core.ProviderMedia{}, playerErr
	}
	tab, tabErr := fetchHongguoVideoTabMedia(ctx, p, videoID, helper, budget)
	if tabErr == nil {
		return tab, nil
	}
	return core.ProviderMedia{}, combineHongguoMediaErrors(playerErr, tabErr)
}

func combineHongguoMediaErrors(playerErr, tabErr error) error {
	playerDashOnly := hongguoErrorFlag(playerErr, "dashOnly")
	tabDashOnly := hongguoErrorFlag(tabErr, "dashOnly")
	if (playerDashOnly || tabDashOnly) &&
		(playerDashOnly || hongguoErrorFlag(playerErr, "missingEpisode")) &&
		(tabDashOnly || hongguoErrorFlag(tabErr, "missingEpisode")) {
		if playerDashOnly {
			return playerErr
		}
		return tabErr
	}
	playerText, tabText := playerErr.Error(), tabErr.Error()
	text := playerText
	if playerText != tabText {
		text = "video_model 接口：" + playerText + "；video_tab 接口：" + tabText
	}
	playerNoCompatible := hongguoErrorFlag(playerErr, "noCompatibleMedia")
	tabNoCompatible := hongguoErrorFlag(tabErr, "noCompatibleMedia")
	noCompatible := (playerNoCompatible || tabNoCompatible) &&
		(playerNoCompatible || hongguoErrorFlag(playerErr, "missingEpisode")) &&
		(tabNoCompatible || hongguoErrorFlag(tabErr, "missingEpisode"))
	return &hongguoMediaError{message: text, noCompatibleMedia: noCompatible}
}

func fetchHongguoPlayerMedia(ctx context.Context, p *hongguoProvider, videoID string, helper bool, budget *hongguoPlaybackBudget) (core.ProviderMedia, error) {
	payload := map[string]any{
		"biz_param": map[string]any{
			"detail_page_version": 0, "device_level": 1, "disable_digg_stat": false, "disable_video_relate_book": false,
			"need_all_video_definition": true, "need_mp4_align": false, "use_os_player": false, "use_server_dns": false,
			"video_platform": 1024,
		},
		"mixed_video_id_map": map[string]any{"1004": []string{videoID}},
		"dr_scene":           "player",
	}
	result, err := p.hongguoPlaybackRequest(ctx, http.MethodPost, hongguoPlayerPath, nil, payload, helper, budget)
	if err != nil {
		return core.ProviderMedia{}, err
	}
	entries := nestedMap(result, "data")
	container := entries
	if inner := nestedMap(entries["1004"]); len(inner) > 0 {
		container = inner
	}
	data := nestedMap(container, videoID)
	if len(data) == 0 {
		return core.ProviderMedia{}, &hongguoMediaError{message: "红果 App 未返回所请求的分集播放信息", missingEpisode: true}
	}
	return hongguoMediaFromModel(ctx, p, hongguoAppVideoModel(data), budget)
}

func fetchHongguoVideoTabMedia(ctx context.Context, p *hongguoProvider, videoID string, helper bool, budget *hongguoPlaybackBudget) (core.ProviderMedia, error) {
	extra := map[string]string{
		"video_id": videoID, "video_id_type": "0", "device_level": "1", "need_all_video_definition": "1",
		"need_mp4_align": "0", "use_os_player": "0", "video_platform": "1024", "source": "0", "from_video_id": "",
	}
	result, err := p.hongguoPlaybackRequest(ctx, http.MethodGet, hongguoVideoTabPath, extra, nil, helper, budget)
	if err != nil {
		return core.ProviderMedia{}, err
	}
	data := nestedMap(nestedMap(nestedMap(result, "data"), "video_model_data"), videoID)
	if len(data) == 0 {
		return core.ProviderMedia{}, &hongguoMediaError{message: "红果 App 未返回所请求的分集播放信息", missingEpisode: true}
	}
	return hongguoMediaFromModel(ctx, p, hongguoAppVideoModel(data), budget)
}

func hongguoPlaybackQuery(deviceID, installID string) map[string]string {
	return map[string]string{
		"aid": "8662", "app_name": "novelread", "version_code": hongguoPlaybackVersionCode, "version_name": hongguoPlaybackVersionName,
		"manifest_version_code": hongguoPlaybackVersionCode, "channel": "vivo_8662_64", "device_platform": "android",
		"device_type": "PGT-AN10", "os_version": "12", "update_version_code": hongguoPlaybackVersionCode,
		"iid": installID, "cdid": uuidLike(), "device_id": deviceID,
	}
}

func (p *hongguoProvider) hongguoPlaybackRequest(ctx context.Context, method, path string, extra map[string]string, payload any, helper bool, budget *hongguoPlaybackBudget) (map[string]any, error) {
	client := p.client
	registerErr := p.ensureHongguoDevice(ctx, helper, "")
	client.mu.Lock()
	deviceID, installID, _ := client.deviceLocked(helper)
	client.mu.Unlock()
	lane := ""
	if helper {
		if deviceID == "" {
			return nil, errors.New("红果辅助设备不可用")
		}
		lane = "hongguo-helper"
	}
	params := hongguoPlaybackQuery(deviceID, installID)
	for key, value := range extra {
		params[key] = value
	}
	var body []byte
	var err error
	if payload != nil {
		body, err = json.Marshal(payload)
		if err != nil {
			return nil, err
		}
	}
	attempts := p.host.Retries()
	if attempts < 1 {
		attempts = 1
	}
	if attempts > 3 {
		attempts = 3
	}
	var lastErr error
	rotations := 0
	attempt := 0
	for attempt < attempts {
		if attempt > 0 {
			if budget.remaining() <= time.Duration(attempt)*time.Second {
				if lastErr != nil {
					return nil, lastErr
				}
				return nil, &hongguoMediaError{message: "红果请求超时", timeout: true}
			}
			select {
			case <-time.After(time.Duration(attempt) * time.Second):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if budget.remaining() <= 0 {
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, &hongguoMediaError{message: "红果请求超时", timeout: true}
		}
		address := hongguoPlaybackBaseURL + path
		ticket, reserveErr := p.host.Reserve(ctx, address, lane)
		if reserveErr != nil {
			lastErr = reserveErr
			var backoff *core.RequestBackoff
			if errors.As(reserveErr, &backoff) || ctx.Err() != nil {
				return nil, reserveErr
			}
			attempt++
			continue
		}
		nowMs := time.Now().UnixMilli()
		signed, signErr := signPlaybackV5(address, params, body, nowMs)
		if signErr != nil {
			lastErr = signErr
			attempt++
			continue
		}
		headers := map[string]string{"User-Agent": hongguoPlaybackUserAgent, "Accept": "application/json"}
		for key, value := range signed.Headers {
			headers[key] = value
		}
		if body != nil {
			headers["Content-Type"] = "application/json; charset=utf-8"
		}
		timeout := hongguoPlaybackRequestBudget
		if remaining := budget.remaining(); remaining < timeout {
			timeout = remaining
		}
		if timeout <= 0 {
			timeout = time.Second
		}
		response, fetchErr := p.host.Fetch(ctx, core.HTTPRequest{
			Label: "红果播放", Method: method, URL: signed.URL, Header: headers, Body: body, Ticket: ticket,
			Limit: core.ProviderMaxBodyBytes, Timeout: timeout, FollowRedirects: true, AnyStatus: true,
		})
		if response.Oversized {
			return nil, errors.New("红果 App 接口未返回有效数据")
		}
		if fetchErr != nil {
			lastErr = fetchErr
			var backoff *core.RequestBackoff
			if errors.As(fetchErr, &backoff) || ctx.Err() != nil {
				return nil, fetchErr
			}
			attempt++
			continue
		}
		if response.Status != http.StatusOK {
			lastErr = fmt.Errorf("红果 App 接口 HTTP %d", response.Status)
			if response.Status >= 400 && response.Status < 500 {
				return nil, lastErr
			}
			attempt++
			continue
		}
		if len(response.Body) == 0 {
			lastErr = errors.New("红果 App 接口未返回有效数据")
			if rotations < hongguoDeviceRotations {
				if regErr := p.ensureHongguoDevice(ctx, helper, deviceID); regErr == nil {
					rotations++
					deviceID, installID, _ = client.device(helper)
					params["device_id"] = deviceID
					params["iid"] = installID
					attempt--
				} else {
					registerErr = regErr
				}
			}
			if registerErr != nil {
				lastErr = fmt.Errorf("红果 App 接口未返回有效数据（设备注册失败：%v）", registerErr)
			}
			attempt++
			continue
		}
		var result map[string]any
		decoder := json.NewDecoder(bytes.NewReader(response.Body))
		decoder.UseNumber()
		if decodeErr := decoder.Decode(&result); decodeErr != nil || result == nil {
			return nil, errors.New("红果 App 接口返回格式异常")
		}
		code := core.FirstNonEmpty(core.MapString(result, "code", "Code", "status_code"), core.MapString(nestedMap(result, "BaseResp"), "StatusCode"))
		if code != "" && code != "0" {
			return nil, &hongguoMediaError{message: "红果 App 接口暂不可用（" + core.Truncate(code, 20) + "）"}
		}
		return result, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, errors.New("红果 App 接口未返回有效数据")
}

func hongguoAppVideoModel(data map[string]any) map[string]any {
	var model map[string]any
	if raw, ok := data["video_model"].(map[string]any); ok {
		model = raw
	}
	if encoded, ok := data["video_model"].(string); ok && encoded != "" {
		if decoded, err := decodeHongguoBase64(encoded); err == nil && len(decoded) > 0 {
			encoded = strings.TrimSpace(string(decoded))
		}
		var parsed map[string]any
		decoder := json.NewDecoder(strings.NewReader(encoded))
		decoder.UseNumber()
		if err := decoder.Decode(&parsed); err == nil {
			model = parsed
		} else {
			model = nil
		}
	}
	if len(model) == 0 && len(anyList(data["video_list"])) > 0 {
		model = map[string]any{"video_list": data["video_list"], "video_duration": data["video_duration"], "duration": data["duration"]}
	}
	if model == nil {
		return map[string]any{}
	}
	return model
}

func hongguoModelVariants(model map[string]any) []any {
	if list, ok := model["video_list"].([]any); ok && len(list) > 0 {
		return list
	}
	if rows, ok := model["video_list"].(map[string]any); ok && len(rows) > 0 {
		keys := make([]string, 0, len(rows))
		for key := range rows {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		out := make([]any, 0, len(keys))
		for _, key := range keys {
			out = append(out, rows[key])
		}
		return out
	}
	return nil
}

func hongguoVariantMeta(variant map[string]any) map[string]any {
	meta := nestedMap(variant, "video_meta")
	if meta == nil {
		return map[string]any{}
	}
	return meta
}

func hongguoUnsupportedVariant(variant map[string]any, meta map[string]any) bool {
	codec := strings.ToLower(core.MapString(meta, "codec_type"))
	return codec == "bytevc2" || strings.Contains(strings.ToLower(core.MapString(variant, "gear_des_key")), "bytevc2")
}

func hongguoVariantQuality(meta map[string]any) int {
	height, _ := strconv.Atoi(strings.TrimSpace(core.MapString(meta, "vheight")))
	if definition, err := strconv.Atoi(hongguoQualityNumber.FindString(core.MapString(meta, "definition"))); err == nil && definition > 0 {
		return definition
	}
	if width, err := strconv.Atoi(strings.TrimSpace(core.MapString(meta, "vwidth"))); err == nil && width > 0 && (height == 0 || width < height) {
		return width
	}
	return height
}

func hongguoMediaFromModel(ctx context.Context, p *hongguoProvider, model map[string]any, budget *hongguoPlaybackBudget) (core.ProviderMedia, error) {
	primary, err := selectHongguoAppMedia(model)
	if err != nil {
		if !hongguoErrorFlag(err, "noCompatibleMedia") {
			return core.ProviderMedia{}, err
		}
		if !hongguoErrorFlag(err, "dashOnly") {
			return hongguoFallbackMedia(ctx, p, model, err, budget)
		}
		if fallback, fallbackErr := hongguoFallbackMedia(ctx, p, model, err, budget); fallbackErr == nil {
			return fallback, nil
		}
		return core.ProviderMedia{}, err
	}
	if !hongguoHasMissingUnsupportedQuality(model, primary) {
		return primary, nil
	}
	if fallback, fallbackErr := hongguoFallbackMedia(ctx, p, model, &hongguoMediaError{message: "红果部分清晰度为不支持的编码"}, budget); fallbackErr == nil {
		return hongguoMergeMediaVariants(primary, fallback), nil
	}
	return primary, nil
}

func selectHongguoAppMedia(model map[string]any) (core.ProviderMedia, error) {
	variants := hongguoModelVariants(model)
	duration, _ := strconv.ParseFloat(core.MapString(model, "video_duration", "duration"), 64)
	durationMs := int64(0)
	if duration > 0 {
		durationMs = int64(duration * 1000)
	}
	var keyErr error
	unsupported := 0
	unaddressed := 0
	type scoredMedia struct {
		media core.ProviderMedia
		score int
	}
	var choices []scoredMedia
	for _, row := range variants {
		variant, _ := row.(map[string]any)
		if variant == nil {
			continue
		}
		meta := hongguoVariantMeta(variant)
		codec := strings.ToLower(core.MapString(meta, "codec_type"))
		if hongguoUnsupportedVariant(variant, meta) {
			unsupported++
			continue
		}
		addresses := hongguoMediaAddresses(variant)
		if len(addresses) == 0 {
			unaddressed++
			continue
		}
		media := core.ProviderMedia{Referer: hongguoMediaReferer, Duration: time.Duration(durationMs) * time.Millisecond}
		encryption := nestedMap(variant, "encrypt_info")
		spade := core.MapString(encryption, "spade_a")
		encrypt, _ := encryption["encrypt"].(bool)
		if spade != "" || encrypt || core.MapString(encryption, "encryption_method") == "cenc-aes-ctr" {
			key, err := hongguoContentKey(spade)
			if err != nil {
				keyErr = err
				continue
			}
			media.CENCKey = key
		}
		height := hongguoVariantQuality(meta)
		media.Quality = height
		score := height * 10
		if codec == "h264" || codec == "avc1" {
			score++
		}
		for _, address := range addresses {
			item := media
			item.URL = address
			choices = append(choices, scoredMedia{media: item, score: score})
		}
	}
	if len(choices) > 0 {
		sort.SliceStable(choices, func(i, j int) bool { return choices[i].score > choices[j].score })
		selected := choices[0].media
		for _, choice := range choices {
			selected.Variants = append(selected.Variants, choice.media)
		}
		return selected, nil
	}
	if keyErr != nil {
		return core.ProviderMedia{}, errors.New("红果 App 媒体密钥不可用: " + keyErr.Error())
	}
	noMedia := func(detail string) error {
		return &hongguoMediaError{message: "红果 App 未返回兼容的媒体：" + detail, noCompatibleMedia: true}
	}
	dynamicList := anyList(nestedMap(model, "dynamic_video")["dynamic_video_list"])
	if len(variants) == 0 && len(dynamicList) > 0 {
		return core.ProviderMedia{}, &hongguoMediaError{message: "这部剧只提供音视频分离的 DASH 线路，暂不支持播放", noCompatibleMedia: true, dashOnly: true}
	}
	if len(variants) == 0 {
		return core.ProviderMedia{}, noMedia("没有返回任何线路")
	}
	if unsupported == 0 {
		return core.ProviderMedia{}, noMedia("返回的线路都没有播放地址")
	}
	if unaddressed == 0 {
		return core.ProviderMedia{}, noMedia("已跳过不支持的编码")
	}
	return core.ProviderMedia{}, noMedia("已跳过不支持的编码，其余线路没有播放地址")
}

func hongguoHasMissingUnsupportedQuality(model map[string]any, media core.ProviderMedia) bool {
	available := map[int]bool{}
	items := media.Variants
	if len(items) == 0 {
		items = []core.ProviderMedia{media}
	}
	for _, item := range items {
		if item.Quality > 0 {
			available[item.Quality] = true
		}
	}
	for _, row := range hongguoModelVariants(model) {
		variant, _ := row.(map[string]any)
		if variant == nil {
			continue
		}
		meta := hongguoVariantMeta(variant)
		if !hongguoUnsupportedVariant(variant, meta) {
			continue
		}
		quality := hongguoVariantQuality(meta)
		if quality > 0 && !available[quality] {
			return true
		}
	}
	return false
}

func hongguoMergeMediaVariants(primary, supplement core.ProviderMedia) core.ProviderMedia {
	primaryItems := primary.Variants
	if len(primaryItems) == 0 {
		primaryItems = []core.ProviderMedia{primary}
	}
	supplementItems := supplement.Variants
	if len(supplementItems) == 0 {
		supplementItems = []core.ProviderMedia{supplement}
	}
	existing := map[int]bool{}
	for _, item := range primaryItems {
		if item.Quality > 0 {
			existing[item.Quality] = true
		}
	}
	combined := append([]core.ProviderMedia(nil), primaryItems...)
	for _, item := range supplementItems {
		if item.Quality > 0 && !existing[item.Quality] {
			existing[item.Quality] = true
			combined = append(combined, item)
		}
	}
	if len(combined) == len(primaryItems) {
		return primary
	}
	sort.SliceStable(combined, func(i, j int) bool { return combined[i].Quality > combined[j].Quality })
	selected := combined[0]
	selected.Variants = combined
	return selected
}

func hongguoFallbackDetail(err error) string {
	if err == nil {
		return ""
	}
	detail := err.Error()
	if strings.HasPrefix(detail, "红果 App 未返回兼容的媒体：") {
		return strings.TrimPrefix(detail, "红果 App 未返回兼容的媒体：")
	}
	if strings.HasPrefix(detail, "红果备用线路") {
		return strings.TrimSpace(strings.TrimPrefix(detail, "红果备用线路"))
	}
	return detail
}

func hongguoFallbackMedia(ctx context.Context, p *hongguoProvider, model map[string]any, original error, budget *hongguoPlaybackBudget) (core.ProviderMedia, error) {
	endpoint := core.MapString(nestedMap(model, "fallback_api"), "fallback_api")
	if endpoint == "" {
		return core.ProviderMedia{}, original
	}
	key := ""
	if budget != nil && budget.fallbacks != nil {
		key = hongguoFallbackKey(endpoint)
		if cached, found := budget.fallbacks[key]; found {
			return core.ProviderMedia{}, &hongguoMediaError{
				message:           original.Error() + "；备用线路：" + hongguoFallbackDetail(cached.err),
				noCompatibleMedia: cached.noCompatibleMedia,
			}
		}
	}
	var lastErr error
	for _, codecType := range hongguoCodecTypes {
		data, err := fetchHongguoFallbackPlay(ctx, p, endpoint, codecType, budget)
		if err != nil {
			if !hongguoErrorFlag(err, "noCompatibleMedia") {
				if budget != nil && budget.fallbacks != nil && !hongguoErrorFlag(err, "timeout") {
					budget.fallbacks[key] = hongguoFallbackCache{err: err}
				}
				return core.ProviderMedia{}, errors.New(original.Error() + "；备用线路：" + hongguoFallbackDetail(err))
			}
			lastErr = err
			continue
		}
		variants, variantsErr := hongguoFallbackVariants(data)
		if variantsErr != nil {
			if budget != nil && budget.fallbacks != nil && !hongguoErrorFlag(variantsErr, "timeout") {
				budget.fallbacks[key] = hongguoFallbackCache{err: variantsErr}
			}
			return core.ProviderMedia{}, errors.New(original.Error() + "；备用线路：" + hongguoFallbackDetail(variantsErr))
		}
		media, selectErr := selectHongguoAppMedia(map[string]any{
			"video_list":     variants,
			"video_duration": core.MapString(data, "video_duration"),
		})
		if selectErr == nil {
			return media, nil
		}
		if !hongguoErrorFlag(selectErr, "noCompatibleMedia") {
			if budget != nil && budget.fallbacks != nil && !hongguoErrorFlag(selectErr, "timeout") {
				budget.fallbacks[key] = hongguoFallbackCache{err: selectErr}
			}
			return core.ProviderMedia{}, errors.New(original.Error() + "；备用线路：" + hongguoFallbackDetail(selectErr))
		}
		lastErr = selectErr
	}
	if lastErr == nil {
		lastErr = errors.New("红果备用线路未返回有效数据")
	}
	if budget != nil && budget.fallbacks != nil {
		budget.fallbacks[key] = hongguoFallbackCache{err: lastErr, noCompatibleMedia: true}
	}
	return core.ProviderMedia{}, &hongguoMediaError{
		message:           original.Error() + "；备用线路：" + hongguoFallbackDetail(lastErr),
		noCompatibleMedia: true,
	}
}

func hongguoFallbackEntries(data map[string]any) []map[string]any {
	var out []map[string]any
	switch list := data["video_list"].(type) {
	case []any:
		for _, row := range list {
			if entry, ok := row.(map[string]any); ok {
				out = append(out, entry)
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(list))
		for key := range list {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if entry, ok := list[key].(map[string]any); ok {
				out = append(out, entry)
			}
		}
	}
	return out
}

func hongguoFallbackVariants(data map[string]any) ([]any, error) {
	seed := core.MapString(data, "key_seed")
	var variants []any
	var versionErr error
	decodedCount := 0
	for _, entry := range hongguoFallbackEntries(data) {
		variant := map[string]any{
			"gear_des_key": core.MapString(entry, "gear_des_key"),
			"video_meta": map[string]any{
				"codec_type": core.MapString(entry, "codec_type"), "definition": core.MapString(entry, "definition"),
				"vwidth": core.MapString(entry, "vwidth"), "vheight": core.MapString(entry, "vheight"),
			},
		}
		for _, key := range []string{"main_url", "backup_url_1", "backup_url_2"} {
			address, err := hongguoDecodePlayURL(core.MapString(entry, key), seed)
			if err != nil {
				if !hongguoErrorFlag(err, "unsupportedPlayUrl") {
					return nil, err
				}
				versionErr = err
				continue
			}
			if address != "" {
				variant[key] = address
				decodedCount++
			}
		}
		spade := core.MapString(entry, "spade_a")
		method := core.MapString(entry, "encryption_method")
		encrypt, _ := entry["encrypt"].(bool)
		if spade != "" || method != "" || encrypt {
			variant["encrypt_info"] = map[string]any{"spade_a": spade, "encryption_method": method, "encrypt": encrypt}
		}
		variants = append(variants, variant)
	}
	if versionErr != nil && decodedCount == 0 {
		return nil, versionErr
	}
	return variants, nil
}

var hongguoFallbackCodecPattern = regexp.MustCompile(`([?&])codec_type=[^&]*`)

func hongguoFallbackAddress(endpoint, codecType string) string {
	if hongguoFallbackCodecPattern.MatchString(endpoint) {
		return hongguoFallbackCodecPattern.ReplaceAllString(endpoint, "${1}codec_type="+codecType)
	}
	separator := "?"
	if strings.Contains(endpoint, "?") {
		separator = "&"
	}
	return endpoint + separator + "codec_type=" + codecType
}

func hongguoFallbackKey(endpoint string) string {
	clean := endpoint
	if hashIndex := strings.Index(clean, "#"); hashIndex >= 0 {
		clean = clean[:hashIndex]
	}
	queryIndex := strings.Index(clean, "?")
	if queryIndex < 0 {
		return clean
	}
	base := clean[:queryIndex]
	ignored := map[string]bool{"codec_type": true, "t": true, "ts": true, "s": true, "sign": true, "signature": true, "expire": true, "expires": true, "nonce": true, "rand": true}
	var kept []string
	for _, part := range strings.Split(clean[queryIndex+1:], "&") {
		if part == "" {
			continue
		}
		rawKey := part
		if separator := strings.Index(part, "="); separator >= 0 {
			rawKey = part[:separator]
		}
		decoded, err := url.QueryUnescape(rawKey)
		if err != nil {
			decoded = rawKey
		}
		if !ignored[strings.ToLower(decoded)] {
			kept = append(kept, part)
		}
	}
	sort.Strings(kept)
	if len(kept) == 0 {
		return base
	}
	return base + "?" + strings.Join(kept, "&")
}

func fetchHongguoFallbackPlay(ctx context.Context, p *hongguoProvider, endpoint, codecType string, budget *hongguoPlaybackBudget) (map[string]any, error) {
	timeout := hongguoPlaybackRequestBudget
	if remaining := budget.remaining(); remaining < timeout {
		timeout = remaining
	}
	if timeout <= 0 {
		return nil, &hongguoMediaError{message: "红果请求超时", timeout: true}
	}
	address := hongguoFallbackAddress(endpoint, codecType)
	response, err := p.host.Fetch(ctx, core.HTTPRequest{
		Label: "红果备用线路", Method: http.MethodGet, URL: address, Limit: core.ProviderMaxBodyBytes, Timeout: timeout,
		FollowRedirects: true, AnyStatus: true,
		Header: map[string]string{"User-Agent": hongguoPlaybackUserAgent, "Accept": "application/json"},
	})
	if err != nil {
		return nil, errors.New("红果备用线路请求失败：" + err.Error())
	}
	if response.Status != http.StatusOK {
		return nil, fmt.Errorf("红果备用线路 HTTP %d", response.Status)
	}
	var result map[string]any
	decoder := json.NewDecoder(bytes.NewReader(response.Body))
	decoder.UseNumber()
	if decodeErr := decoder.Decode(&result); decodeErr != nil || result == nil {
		return nil, errors.New("红果备用线路未返回有效数据")
	}
	data := nestedMap(nestedMap(result, "video_info"), "data")
	if len(data) == 0 {
		return nil, errors.New("红果备用线路未返回有效数据")
	}
	return data, nil
}

func hongguoDecodePlayURL(encoded, seed string) (string, error) {
	if encoded == "" || seed == "" {
		return encoded, nil
	}
	key, err := decodeHongguoBase64(seed)
	if err != nil {
		return encoded, nil
	}
	raw, err := decodeHongguoBase64(encoded)
	if err != nil {
		return encoded, nil
	}
	if len(raw) < 20 || raw[0] != 0xa8 || raw[1] != 0x00 || (len(raw)-4)%16 != 0 {
		return encoded, nil
	}
	for _, salt := range hongguoPlayURLSalts {
		if address := hongguoDecryptPlayURL(raw, key, salt); address != "" {
			return address, nil
		}
	}
	version := int(raw[2]) | int(raw[3])<<8
	return "", &hongguoMediaError{message: fmt.Sprintf("红果备用线路编码版本 %d 暂不支持", version), unsupportedPlayURL: true}
}

func hongguoDecryptPlayURL(raw, key []byte, salt string) string {
	saltBytes, err := hex.DecodeString(salt)
	if err != nil {
		return ""
	}
	inner := sha512.Sum512(key)
	outerInput := make([]byte, 0, len(inner)+len(saltBytes))
	outerInput = append(outerInput, inner[:]...)
	outerInput = append(outerInput, saltBytes...)
	digest := sha512.Sum512(outerInput)
	block, err := aes.NewCipher(digest[:16])
	if err != nil {
		return ""
	}
	ciphertext := raw[4:]
	if len(ciphertext) == 0 || len(ciphertext)%aes.BlockSize != 0 {
		return ""
	}
	plain := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, digest[16:32]).CryptBlocks(plain, ciphertext)
	pad := int(plain[len(plain)-1])
	if pad < 1 || pad > 16 || pad > len(plain) {
		return ""
	}
	for index := len(plain) - pad; index < len(plain); index++ {
		if int(plain[index]) != pad {
			return ""
		}
	}
	address := string(plain[:len(plain)-pad])
	if !hongguoPlayURLPattern.MatchString(address) {
		return ""
	}
	return address
}

func hongguoMediaAddresses(info map[string]any) []string {
	var addresses []string
	seen := map[string]bool{}
	var add func(any)
	add = func(value any) {
		switch value := value.(type) {
		case string:
			address := strings.TrimSpace(value)
			if len(address) > 8192 {
				return
			}
			if !core.IsProviderHTTPMediaURL(address) {
				decoded, err := decodeHongguoBase64(address)
				if err != nil {
					return
				}
				address = strings.TrimSpace(string(decoded))
			}
			if core.IsProviderHTTPMediaURL(address) && !seen[address] {
				seen[address] = true
				addresses = append(addresses, address)
			}
		case []any:
			for _, item := range value {
				add(item)
			}
		}
	}
	for _, key := range []string{"main_url", "backup_url", "backup_url_1", "backup_url_2", "backup_urls", "url_list"} {
		add(info[key])
	}
	return addresses
}
