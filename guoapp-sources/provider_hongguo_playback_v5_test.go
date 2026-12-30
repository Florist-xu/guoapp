package sources

import (
	"crypto/md5"
	"crypto/sha512"
	"encoding/hex"
	"sync"
	"testing"
	"time"
)

var testStream []byte
var testStreamPos int

func resetPlaybackTestRandom() {
	seed := sha512.Sum512([]byte("playback-v5-test-stream"))
	testStream = append([]byte(nil), seed[:]...)
	for len(testStream) < 4096 {
		next := sha512.Sum512(testStream)
		testStream = append(testStream, next[:]...)
	}
	testStreamPos = 0
	playbackV5Random = func(size int) []byte {
		out := make([]byte, size)
		copy(out, testStream[testStreamPos:testStreamPos+size])
		testStreamPos += size
		return out
	}
	playbackV5Process = struct {
		sync.Mutex
		initialized bool
		nonce       string
		started     int64
	}{}
}

func md5SumTest(data []byte) []byte {
	sum := md5.Sum(data)
	return sum[:]
}

func mustHexTest(t *testing.T, text string) []byte {
	t.Helper()
	out, err := hex.DecodeString(text)
	if err != nil {
		t.Fatalf("hex: %v", err)
	}
	return out
}

func TestPlaybackV5Vectors(t *testing.T) {
	qh := mustHexTest(t, "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff")
	bm := mustHexTest(t, "8899aabbccddeeff0011223344556677")
	if got := int32(playbackV5IV(qh, bm, 1700000000)); got != -81756232 {
		t.Fatalf("IV = %d, want -81756232", got)
	}
	ts := uint32(1700000000)
	for playbackV5IV(qh, bm, ts)&15 != 12 {
		ts++
	}
	if ts != 1700000003 {
		t.Fatalf("branch ts = %d, want 1700000003", ts)
	}
	f13, err := playbackV5Hash(qh, bm, ts)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if hex.EncodeToString(f13) != "8332dd728bb60ef5ffc9433f1a5be962e6987c04" {
		t.Fatalf("hash = %s", hex.EncodeToString(f13))
	}
	signKey := mustPlaybackHex(playbackV5SignKeyHex)
	ckey := md5SumTest(signKey[:16])
	civ := md5SumTest(signKey[16:32])
	source := make([]byte, 300)
	for i := range source {
		source[i] = byte(i*37 + 11)
	}
	cases := []struct {
		ts  uint32
		hex string
	}{
		{ts: 1700000000, hex: "964b30557a9b44e90f735875a2c7ec11361ba0addaeb14395f83a8c5f217bc6187ebd0fd1a3be489aed3f81542670cb3d7bb004d7a8fb4d9fe63686d92b75c01270b5095aadb842b4e3398b5f207ac5376dbc0e51a2b54799fc3c80522577ca3c6eb303d5a7fa4c9ee13185d92a7ccf3167b4085bacb741b3f6388add2f31c43668b90ddea1b44698ef3d8f52243ec93b7db00255a6b14bbde03084562973ce1076b50759abbe40b2f53789dd2e70c33563b80cdea0fb4597fa3e8ed0233dc81a6cbd0153a5b04abceb3183d7283acd1f75b40658aaf54f91e036885a2d77c23472b90bdcaffa4496ed3b8dd12274c7197bbe00d3a4f7499bee3082d52779cc1e60b30557a9fc4e90e33587da2c7ec11365b80a5caef14395e83a8cdf2173c6186abd0f51a3f6489aed3f81d42"},
		{ts: 1700000001, hex: "460b10557a9fc4eb0f33587db2c36c13371ba0adcaeb943b5e8388c5f213bc6386abd0f51a3fe48bafd3d81d42678cb3d6bb204d7a8bb4dbfe23486592b3dc03270b5095aadf042b4e7398b5f203ac5176dbe0e51a2bd47b9f83c80d2257fca1c6ab30355a7ba4c9ef13385592a3ccf3163b4085aacb74193e23a8add2f31c4366cbb0ddea1f446b8ff3f8fd22476c91b69b20254a6b14b9df0328457293bce3062b507d8abfe40b2e53789dc2e78c33567ba0cdea0bb4597ea3c8e512375c83a6cbd0153a5b84a9cff3383d6283acd3f71b406d8aab54f91e034885a2d3fc21462b90b5dafba44b6f9398d50223cc7196fbe0052a4ff499bfe3082d52779cc1e60b30557a9fc4e90e33587da2c7ec11365b80a5caef14395e83a8cdf2173c6186abd0f51a3f6489aed3f81d42"},
		{ts: 1700000002, hex: "b30b10556a9f44e90f33787da2c7ec11365ba0adcaeb943b5f83a8c5e2133c6187abf0fd0a3be489af93f81d42638cb1d7fb004d7a8fb4d9fe63686592b75c01260b509daadb84294e3398bde2072c53769be0ed0a2f54799fc3c80532577ca3c7eb103d4a7fa4cbee53385d92a3ccf1177b608dbacff4193e23a8adc2f39c4366cb90ddea1b446b8ef3d8f53247ec93b6db20255a6f94bbde03284d6293bce1076b50758abbe4092f53589dd2e38c31567b80cdfa0bb4597fa3e8ed12375c81a7cbd01d3a5b84a9cfb3383d62872cd3f65b60658aafd4fb1e434885b2d7fc21462bb0bdcafba44b6e9398d50223cc7397fbe0053a4ff49bbfe3082d52779cc1e60b30557a9fc4e90e33587da2c7ec11365b80a5caef14395e83a8cdf2173c6186abd0f51a3f6489aed3f81d42"},
		{ts: 1700000003, hex: "710b10557a9fc4e90e335875a2c7ec13365ba0a5daeb143b5f83a8c5f2173c6387abf0fd1a3b648bae93f81542630cb3d6bb004d6a8f34dbff63686592b3dc03270b709daadb042b4e7398b5e207ac5177dbc0ed1a2fd4799fc3c80522537ca1c7eb30355a7f24c9ee53185592a34cf1163b608dbacff4193f2388a5c2f71c4166cb90ddea1fc4698eb3f8f52243ec91b7db00255a6f14bbdf43084572973ce1076b507d9abfe4092f53589dd2e78c31567b80c5ea0fb4597ea3e8ed02335c83a6cbf0153a5b84abceb338356283acd1f71b406d9aaf54f91e434885a2d7fc23476bb0bddaffa44b6f9398d502274c7397fbe0052a4f7499bfe3082d52779cc1e60b30557a9fc4e90e33587da2c7ec11365b80a5caef14395e83a8cdf2173c6186abd0f51a3f6489aed3f81d42"},
	}
	for _, c := range cases {
		got, err := playbackV5Carrier(ckey, civ, source, c.ts)
		if err != nil {
			t.Fatalf("carrier: %v", err)
		}
		if hex.EncodeToString(got) != c.hex {
			t.Fatalf("carrier ts=%d mismatch", c.ts)
		}
	}
	msg := mustHexTest(t, "00112233445566778899aabbccddeeff0102030405060708090a0b0c0d0e0f10")
	xkey := sha512.Sum512([]byte("xmxor-key"))
	if got := hex.EncodeToString(playbackV5Xmxor(msg, xkey[:])); got != "76bb260c06567206d915531555e1cc4449bba468bdaf267f461287043933fab7" {
		t.Fatalf("xmxor = %s", got)
	}
	resetPlaybackTestRandom()
	if got := playbackV5Helios(1700000000); got != "gsd6oSNNnjbDcW6GZ4ER32EYDrOAqK2HQO5VpSJrCimFS7nS" {
		t.Fatalf("helios = %s", got)
	}
	resetPlaybackTestRandom()
	who := playbackV5Who{deviceID: "1234567890123456789", versionName: "7.4.5.32", osVersion: "12", deviceType: "PGT-AN10", channel: "vivo_8662_64", deviceBrand: "HONOR"}
	if got := playbackV5Medusa(qh, f13, ts, who, 1700000000123); got != "BvFTZS66HK9KhF4mPET9SSGcnzMhnwABR4q/H6XSgQEBWPxzfz+JGccYgWgD+zhbwqIcBw0pgI4ZwodHW038kCwdZIZbC+7LiyzJdtJVy0WKrezah5C7sTH+Lm/Vnyb++fwGJKRQPkAWFpzfdphlRarNTc3E8GJ9imcUr3g0EBybkUkrGFB4E5ixjAdS5rmja2mIdznHO/fMY65ak9gQgvCJNovx8cJ6lr6KxMcJTWSSyx2/imb0msUhSaCDBcabEBVXGxAwf62DHG5/1xHen4/S81EktDzsFjjJC6lRLtuBeBhclih94s1GnL1GGBSTovH2rss2xhij8Rd6jOmqQiOp19hlZT+S2SuBJ6CZeNrKxC8X7vU+Qm/EQ8x/z9ND6KprXkNArK2Lk/cyIhtuQSdxO/+dTBdbInrzU5siYW/ImJ/TEvmcVV2u3Id98gqBZkDjGD8VSEESo/U/a6ByALilOy6QQ8luCDMnYyINsegJtRU1pSyZO/MQRV03YAKxICRoKBOd7yp7DVc2Xjx4dw9YgV6MdnwXDLRwrppID65ZoNwYknq1tNtnHSQu8yxJJITplMf9hSENbSDBmadUp22An1lTR3PfXqk5Pee4UuhlT5lURbKHkxUwogZFAI+/K9lpW2AbehHsT0C0A0skrq7ZIh0dKUb2M3bS69rcM5Wf3VdH18X/+OfK//jnyuPR" {
		t.Fatalf("medusa = %s", got)
	}
	values := map[string]string{
		"aid": "8662", "app_name": "novelread", "version_code": "74532", "version_name": "7.4.5.32",
		"manifest_version_code": "74532", "channel": "vivo_8662_64", "device_platform": "android",
		"device_type": "PGT-AN10", "os_version": "12", "update_version_code": "74532",
		"iid": "2234567890123456789", "cdid": "11111111-2222-3333-4444-555555555555", "device_id": "1234567890123456789",
	}
	resetPlaybackTestRandom()
	signed, err := signPlaybackV5("https://api5-normal-sinfonlinea.fqnovel.com/novel/player/multi_video_model/player/v1", values, []byte(`{"hello":"world"}`), 1700000000123)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	if signed.URL != "https://api5-normal-sinfonlinea.fqnovel.com/novel/player/multi_video_model/player/v1?_rticket=1700000000167&aid=8662&app_name=novelread&cdid=11111111-2222-3333-4444-555555555555&channel=vivo_8662_64&device_id=1234567890123456789&device_platform=android&device_type=PGT-AN10&iid=2234567890123456789&manifest_version_code=74532&os_version=12&update_version_code=74532&version_code=74532&version_name=7.4.5.32" {
		t.Fatalf("sign url = %s", signed.URL)
	}
	for key, want := range map[string]string{
		"X-Khronos": "1700000000", "X-Helios": "gsd6oSNNnjbDcW6GZ4ER32EYDrOAqK2HQO5VpSJrCimFS7nS",
		"X-Medusa": "BfFTZS26HK9JhF4mP0T9SSKcnzOfHwAB2IpabHlpgQYCGP8ghZRevfIqj43M8TcaFNCeu9TgYKt1FBLL0na3hEy/JAhtySLY8yGgjE5GWx2LbA//YzHmc2jNpVEN4Lq2Ix1E2ytaNY3dOE3fkawCrbE8BonDB9uIH4VMzmWg/OT2cZzp6XotZt2bG/rkOX6/Cpk+ql1Cjhwllk1OGeeA7/iHmSyzkkPkM0iAQE1Cbst2KqtYcD9iotrG6wHK/wO0d6EJj1hObKZ0KePjOoompQZz1AbRZRLtu1TPdXXKkuMK7cYpf2FH13pb4gI7Vzpa6CXdhDPaQEuZmrCO6qsvX1UK+5bDw+85Z7LgxD2J1eYNL3KFnZ/3RTzCbKjFixLS+3QOi8rGutRKT5jGhLdy3s101diw9VihJDkKk7fU72QCZYMUg+lWJCH64CYqTmxYC5gZdxqUbt6QO0eVsnfhak4niAJ8oXeOjZBMZp/K46r7Bw8Q+O4ky8+op314eaq4Aie9ULcxQnzSDZbTjsjLCXWYkYlorcvuLm10fkp3uvfcHLGdgcxbxtzy5/wCu56PvK8fbV5VIhuZanySDcVDsuhu7Bx0PnBHz5Qtrs2H4RFnjwI6D3MginDD+D+cCKXVdCzV/WtijzLyQV647a1+eYg21/NJqtv4pE9oH00bO9WBREF8l/P/+teJ//rXiaXW", "X-SS-STUB": "FBC24BCC7A1794758FC1327FCFEBDAF6",
		"Content-Type": "application/json; charset=utf-8",
	} {
		if signed.Headers[key] != want {
			t.Fatalf("sign header %s = %s", key, signed.Headers[key])
		}
	}
	getValues := map[string]string{}
	for k, v := range values {
		getValues[k] = v
	}
	for k, v := range map[string]string{"video_id": "7722811541648591934", "video_id_type": "0", "device_level": "1"} {
		getValues[k] = v
	}
	resetPlaybackTestRandom()
	signedGet, err := signPlaybackV5("https://api5-normal-sinfonlinea.fqnovel.com/reading/bookapi/video_tab/multi_video_model/v1/", getValues, nil, 1700000000456)
	if err != nil {
		t.Fatalf("sign get: %v", err)
	}
	if signedGet.URL != "https://api5-normal-sinfonlinea.fqnovel.com/reading/bookapi/video_tab/multi_video_model/v1/?_rticket=1700000000468&aid=8662&app_name=novelread&cdid=11111111-2222-3333-4444-555555555555&channel=vivo_8662_64&device_id=1234567890123456789&device_level=1&device_platform=android&device_type=PGT-AN10&iid=2234567890123456789&manifest_version_code=74532&os_version=12&update_version_code=74532&version_code=74532&version_name=7.4.5.32&video_id=7722811541648591934&video_id_type=0" {
		t.Fatalf("sign get url = %s", signedGet.URL)
	}
	for key, want := range map[string]string{"X-Helios": "gsd6oSNNnjbDcW6GZ4ER32EYDrOAqK2HQO5VpSJrCimFS7nS", "X-Medusa": "BfFTZS26HK9JhF4mP0T9SSKcnzOfHwABUcp6ZHlpgd8AGDfA1nL47HP9kQ3+YJ0wLjP6sfgHsxRUuoVR24QJXT3lZkGJt8X//qSoSBAI7wwvHEqsTAX8d+f9kMDKNWfj92C8PjyL6LB6HgDm223WSPrF1DcgzgrJUm6uZBLxxZjc5ArffrDm9oGBXM8sNm4mp5uajPCBX1OIfrNsItR4rlEF1tu6J0SLkgblV1PwyzYsJZ76WtzIVhvkmcXiZhebAjf2Bjc6CJMo9KICtsfw0naN0uDk8ptQzyrKU1FJ2hwsaQO7vG1SYWFf2ocvSkaG+pFubJUznQImbvio03wYl7sj/fzy5IcRnqXhvA+Uu7oAqVpOqxmdjBQ6w01D1G7KVxk5rz5FatGyi/bxk94o6yq+vkkXWZQTdQF4OETkXeGcEo6vVcZ5ag4x0WQJFZGAEGi1IgyTJI+sKRtpaY2R49I8zCeJK/5EUCCWIBsocNT3hRdS8vy+Eb/xPRJ4eaq4Aie9ULcxQnzSDZbTjsjLCXWYkYlorcvuLm10fkp3uvfcHLGdgcxbxtzy5/wCu56PvK8fbV5VIhuZanySDcVDsuhu7Bx0PnBHz5Qtrs2H4RFnjwI6D3MginDD+D+cCKXVdCzV/WtijzLyQV647a1+eYg21/NJqtv4pE9oH00bO9WBREF8l+j/+teJ//rXiaXW"} {
		if signedGet.Headers[key] != want {
			t.Fatalf("sign get header %s = %s", key, signedGet.Headers[key])
		}
	}
	if _, exists := signedGet.Headers["X-SS-STUB"]; exists {
		t.Fatalf("GET sign should not include X-SS-STUB")
	}
	url, err := hongguoDecodePlayURL("qAABANjLdVMvT/2ghUOgQFAok10isoKrirSoNdRMuAzpsb6DOy32xe/SvoLJO9ctHtNtGA==", "ABEiM0RVZneImaq7zN3u/w==")
	if err != nil || url != "https://v26-web.douyinvod.com/abc/def?sign=123" {
		t.Fatalf("decodePlayUrl = %q, %v", url, err)
	}
	_ = time.Second
}
