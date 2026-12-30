package sources

import (
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math/bits"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// 红果 7.4.5.32 播放接口签名（X-Khronos / X-Helios / X-Medusa）。
// 与站源脚本 hongguo_module.js 中 signPlaybackV5 保持一致。

var playbackV5Random = func(size int) []byte {
	out := make([]byte, size)
	if _, err := rand.Read(out); err != nil {
		return make([]byte, size)
	}
	return out
}

var playbackV5Process struct {
	sync.Mutex
	initialized bool
	nonce       string
	started     int64
}

func playbackV5ProcessInfo(nowMs int64) (string, int64) {
	playbackV5Process.Lock()
	defer playbackV5Process.Unlock()
	if !playbackV5Process.initialized {
		nonce := "A" + strings.NewReplacer("+", "-", "/", "_").Replace(base64.RawStdEncoding.EncodeToString(playbackV5Random(18)))
		playbackV5Process.nonce = nonce
		playbackV5Process.started = nowMs
		playbackV5Process.initialized = true
	}
	return playbackV5Process.nonce, playbackV5Process.started
}

func playbackV5Le32(value uint32) []byte {
	return []byte{byte(value), byte(value >> 8), byte(value >> 16), byte(value >> 24)}
}

func playbackV5IV(queryHash, bodyMD5 []byte, ts uint32) uint32 {
	value := uint32(0x20230928)
	sources := [][]byte{queryHash, bodyMD5, playbackV5Le32(ts)}
	for _, data := range sources {
		for index, b := range data {
			if index&1 == 0 {
				value = (value >> 4) ^ value ^ (value << 6) ^ uint32(b)
			} else {
				value = ^((value >> 7) ^ value ^ (uint32(b) | (value << 12)))
			}
		}
	}
	return value
}

func playbackV5Hash(queryHash, bodyMD5 []byte, ts uint32) ([]byte, error) {
	if len(queryHash) != 32 || len(bodyMD5) != 16 {
		return nil, errors.New("V5 hash requires a 32-byte query hash and a 16-byte body hash")
	}
	if playbackV5IV(queryHash, bodyMD5, ts)&15 != 12 {
		return nil, errors.New("Unsupported V5 hash branch")
	}
	iv := uint32(0x9d4a97c2)
	count := int32(iv) + int32(ts)
	table := make([]uint32, len(playbackV5HashTable))
	for index, value := range playbackV5HashTable {
		table[index] = bits.RotateLeft32(value, -int((count+1)&255))
	}
	shift := uint((count + 2) & 7)
	paddingValues := [4]byte{0xfa, 0x45, 0x61, 0xd7}
	var data []byte
	data = append(data, queryHash...)
	data = append(data, bodyMD5...)
	data = append(data, playbackV5Le32(ts)...)
	for _, value := range paddingValues {
		v := uint32(value) | (uint32(value) << 8)
		data = append(data, byte((v>>shift)&255))
	}
	data = append(data, 0, 0, 0, 0, 0, 0, 1, 0xa0)
	words := make([]uint32, 0, 128)
	for index := 0; index < len(data); index += 4 {
		words = append(words, uint32(data[index])<<24|uint32(data[index+1])<<16|uint32(data[index+2])<<8|uint32(data[index+3]))
	}
	for index := 0; index < 112; index++ {
		x := words[index+1]
		y := words[index+14]
		next := words[index] + words[index+9] +
			(bits.RotateLeft32(x, 14) ^ bits.RotateLeft32(x, 25) ^ (x >> 3)) +
			(bits.RotateLeft32(y, 13) ^ bits.RotateLeft32(y, 15) ^ (y >> 10))
		words = append(words, next)
	}
	initialValues := [8]uint32{0x7aba4fc8, 0x67166507, 0x6403fa00, 0x340f512f, 984304912, 3005047866, 2874125293, 2152413264}
	var initial [8]uint32
	for index, value := range initialValues {
		initial[index] = bits.RotateLeft32(value, -int(count))
	}
	state := initial
	for index := 0; index < 96; index++ {
		base := int32(iv) + int32(index)
		choose := ((state[4] ^ state[0]) & state[1]) ^ state[4]
		sigma1 := bits.RotateLeft32(state[1], 26) ^ bits.RotateLeft32(state[1], 21) ^ bits.RotateLeft32(state[1], 7)
		mixed := words[int(base)&127] + choose + sigma1 + table[int(base)&63] + state[6]
		sigma0 := bits.RotateLeft32(state[3], 30) ^ bits.RotateLeft32(state[3], 19) ^ bits.RotateLeft32(state[3], 10)
		majority := (state[3] & state[5]) | ((state[3] | state[5]) & state[2])
		old := state[7]
		copy(state[1:], state[:7])
		state[0] = old
		state[7] = sigma0 + majority + mixed
		state[0] = old + mixed
	}
	digest := make([]byte, 32)
	for index := 0; index < 8; index++ {
		binary.BigEndian.PutUint32(digest[index*4:], state[index]+initial[index])
	}
	folded := make([]byte, 16)
	for index := 0; index < 16; index++ {
		folded[index] = digest[index] ^ digest[index+16]
	}
	check := uint32(0x20220420)
	for index := 0; index < 12; index++ {
		even := index&1 == 0
		shift := uint(5)
		if even {
			shift = 3
		}
		temp := (check >> shift) ^ check
		if even {
			check = (uint32(folded[index]) ^ (check << 7)) ^ temp
		} else {
			check = ^(uint32(folded[index]) | (check << 11)) ^ temp
		}
	}
	out := append([]byte(nil), folded...)
	out = append(out, playbackV5Le32(((check|4)^0x1000000)|0x20)...)
	return out, nil
}

func playbackV5Carrier(keyBytes, ivBytes, sourceBytes []byte, ts uint32) ([]byte, error) {
	if len(keyBytes) != 16 || len(ivBytes) != 16 || len(sourceBytes) < 248 {
		return nil, errors.New("V5 carrier requires 16-byte key/IV and at least 248 source bytes")
	}
	variant := int(ts & 3)
	box := playbackV5Sbox[variant*256 : (variant+1)*256]
	conTable := [4][4]int{{2, 0, 3, 1}, {1, 3, 2, 0}, {3, 2, 1, 0}, {2, 3, 1, 0}}[variant]
	orderTable := [4][16]int{
		{0, 9, 14, 15, 4, 13, 2, 7, 8, 1, 6, 3, 12, 5, 10, 11},
		{0, 9, 14, 11, 4, 13, 2, 3, 8, 1, 6, 15, 12, 5, 10, 7},
		{0, 9, 14, 3, 4, 13, 2, 15, 8, 1, 6, 11, 12, 5, 10, 7},
		{0, 9, 14, 15, 4, 13, 2, 3, 8, 1, 6, 11, 12, 5, 10, 7},
	}[variant]
	initial := [4]uint32{0xbbb5de72, 0xd4638d5b, 0x92a5f73b, 0x89f8a1c9}[variant]
	initialBytes := playbackV5Le32(initial)
	var expanded [48]byte
	for index := 0; index < 16; index++ {
		expanded[index] = initialBytes[index&3] ^ keyBytes[index]
	}
	rounds := 8
	for index := 4; index < 12; index++ {
		at := 4 * (index - 1)
		a, b, c, d := expanded[at], expanded[at+1], expanded[at+2], expanded[at+3]
		if index&3 == 0 {
			next := byte(((initial >> uint(rounds&24)) ^ uint32(box[b])) & 255)
			b = box[c]
			c = box[d]
			d = box[a]
			a = next
		}
		rounds += 2
		expanded[at+4] = a ^ expanded[at-12]
		expanded[at+5] = b ^ expanded[at-11]
		expanded[at+6] = c ^ expanded[at-10]
		expanded[at+7] = d ^ expanded[at-9]
	}
	xt := func(value byte) byte {
		return (value << 1) ^ map[bool]byte{true: 0x1b, false: 0}[value&128 != 0]
	}
	block := func(value []byte) []byte {
		var rows [4][4]byte
		for index := 0; index < 4; index++ {
			copy(rows[index][:], value[index*4:index*4+4])
		}
		addCon := func(offset int) {
			for i := 0; i < 4; i++ {
				for j := 0; j < 4; j++ {
					rows[i][j] ^= expanded[(offset+i)*4+conTable[j]]
				}
			}
		}
		addCon(0)
		for round := 1; round <= 2; round++ {
			for i := 0; i < 4; i++ {
				for j := 0; j < 4; j++ {
					rows[i][j] = box[rows[i][j]]
				}
			}
			before := rows
			for i := 0; i < 4; i++ {
				rows[i] = before[conTable[i]]
			}
			var flat [16]byte
			for i := 0; i < 4; i++ {
				copy(flat[i*4:i*4+4], rows[i][:])
			}
			for index := 0; index < 16; index++ {
				rows[index/4][index%4] = flat[orderTable[index]]
			}
			if round == 1 {
				for i := 0; i < 4; i++ {
					var permuted [4]byte
					for j := 0; j < 4; j++ {
						permuted[j] = rows[i][conTable[j]]
					}
					rows[i] = permuted
				}
				for index := 0; index < 4; index++ {
					mixed := rows[0][index] ^ rows[1][index] ^ rows[2][index] ^ rows[3][index]
					first := rows[0][index]
					rows[0][index] ^= mixed ^ xt(rows[0][index]^rows[1][index])
					rows[1][index] ^= mixed ^ xt(rows[1][index]^rows[2][index])
					rows[2][index] ^= mixed ^ xt(rows[2][index]^rows[3][index])
					rows[3][index] ^= mixed ^ xt(rows[3][index]^first)
				}
			}
			addCon(round * 4)
		}
		for i := 0; i < 4; i++ {
			for j := 0; j < 4; j++ {
				rows[i][j] ^= expanded[(4+i)*4+j]
			}
		}
		out := make([]byte, 0, 16)
		for i := 0; i < 4; i++ {
			out = append(out, rows[i][:]...)
		}
		return out
	}
	wire := [8]uint{6, 5, 3, 4, 2, 7, 1, 0}
	compact := [8]uint{1, 7, 3, 6, 2, 0, 4, 5}
	var plaintext [32]byte
	for i := 0; i < 31; i++ {
		for j := 0; j < 8; j++ {
			plaintext[i] |= ((sourceBytes[i*8+j] >> wire[j]) & 1) << compact[j]
		}
	}
	plaintext[31] = 1
	input := make([]byte, 16)
	for index := 0; index < 16; index++ {
		input[index] = plaintext[index] ^ ivBytes[index]
	}
	first := block(input)
	for index := 0; index < 16; index++ {
		input[index] = plaintext[index+16] ^ first[index]
	}
	key := append(first, block(input)...)
	out := make([]byte, 1, 1+len(sourceBytes))
	out[0] = key[31]
	out = append(out, sourceBytes...)
	for i := 0; i < 31; i++ {
		for j := 0; j < 8; j++ {
			at := 1 + i*8 + j
			out[at] = (out[at] & ^(1 << wire[j])) | (((key[i] >> compact[j]) & 1) << wire[j])
		}
	}
	return out, nil
}

type playbackV5Field struct {
	tag    int
	number uint64
	data   []byte
	isNum  bool
}

func playbackV5Num(tag int, value int64) playbackV5Field {
	zig := value * 2
	if value < 0 {
		zig = -value*2 - 1
	}
	return playbackV5Field{tag: tag, number: uint64(zig), isNum: true}
}

func playbackV5Bytes(tag int, value []byte) playbackV5Field {
	return playbackV5Field{tag: tag, data: value}
}

func playbackV5String(tag int, value string) playbackV5Field {
	return playbackV5Field{tag: tag, data: []byte(value)}
}

func playbackV5Proto(fields []playbackV5Field) []byte {
	var out []byte
	for _, field := range fields {
		if field.isNum {
			out = binary.AppendUvarint(out, uint64(field.tag*8))
			out = binary.AppendUvarint(out, field.number)
			continue
		}
		if len(field.data) == 0 {
			continue
		}
		out = binary.AppendUvarint(out, uint64(field.tag*8+2))
		out = binary.AppendUvarint(out, uint64(len(field.data)))
		out = append(out, field.data...)
	}
	return out
}

func playbackV5Xmxor(data, key []byte) []byte {
	encoded := make([]byte, len(data))
	for index := range data {
		at := (index * 4) & 28
		d0, d1 := key[at], key[at+1]
		mixed := bits.RotateLeft8(data[index], 4) + d0
		mixed = ^mixed ^ d1
		mixed = bits.RotateLeft8(mixed, 3)
		mixed += d1
		mixed ^= d0
		encoded[len(data)-index-1] = ^mixed
	}
	lastIndex := len(encoded) - 1
	last := encoded[lastIndex] ^ encoded[lastIndex-1]
	first := encoded[0]
	encoded[0] = ^last + first
	encoded[1] = (encoded[0] ^ encoded[lastIndex] ^ 254) + encoded[1]
	encoded[2] = encoded[2] + ((last - first) ^ bits.RotateLeft8(encoded[1], 3) ^ 2)
	for index := 0; index < len(encoded)-4; index++ {
		mixed := bits.RotateLeft8(encoded[index+2], 3) ^ encoded[index+1] ^ byte(index+3)
		encoded[index+3] = ^mixed + encoded[index+3]
	}
	encoded[lastIndex] ^= encoded[lastIndex-1]
	sum := 0
	for index := 1; index < len(encoded); index++ {
		sum += int(encoded[index])
	}
	encoded[0] = byte(int(encoded[0]^encoded[1]) + sum)
	return encoded
}

func playbackV5Pad16(data []byte) []byte {
	padding := 16 - len(data)%16
	out := make([]byte, len(data)+padding)
	copy(out, data)
	for index := len(data); index < len(out); index++ {
		out[index] = byte(padding)
	}
	return out
}

func playbackV5Helios(ts uint32) string {
	prefix := playbackV5Random(4)
	digest := md5.Sum(append(append([]byte(nil), prefix...), []byte("8662")...))
	ascii := []byte(hex.EncodeToString(digest[:]))
	left := binary.LittleEndian.Uint64(ascii[0:8])
	right := binary.LittleEndian.Uint64(ascii[8:16])
	queue := []uint64{binary.LittleEndian.Uint64(ascii[16:24]), binary.LittleEndian.Uint64(ascii[24:32])}
	var keys [34]uint64
	for index := range keys {
		keys[index] = left
		mixed := (bits.RotateLeft64(right, -8) + left) ^ uint64(index)
		queue = append(queue, mixed)
		left = mixed ^ bits.RotateLeft64(left, 3)
		right = queue[0]
		queue = queue[1:]
	}
	data := playbackV5Pad16([]byte(strconv.FormatUint(uint64(ts), 10) + "-646637794-8662"))
	for offset := 0; offset < len(data); offset += 16 {
		a := binary.LittleEndian.Uint64(data[offset:])
		b := binary.LittleEndian.Uint64(data[offset+8:])
		for _, key := range keys {
			b = key ^ (a + bits.RotateLeft64(b, -8))
			a = b ^ bits.RotateLeft64(a, 3)
		}
		binary.LittleEndian.PutUint64(data[offset:], a)
		binary.LittleEndian.PutUint64(data[offset+8:], b)
	}
	return base64.StdEncoding.EncodeToString(append(prefix, data...))
}

type playbackV5Who struct {
	deviceID    string
	versionName string
	osVersion   string
	deviceType  string
	channel     string
	deviceBrand string
}

func playbackV5Medusa(queryHash, f13 []byte, ts uint32, who playbackV5Who, nowMs int64) string {
	nonceText, started := playbackV5ProcessInfo(nowMs)
	flags := make([]byte, 8)
	deviceInfo := playbackV5Proto([]playbackV5Field{
		playbackV5Num(1, 1), playbackV5Num(2, 2), playbackV5String(3, "8662"), playbackV5String(4, who.deviceID),
		playbackV5String(5, nonceText), playbackV5String(6, "!noperm!"), playbackV5String(12, "Asia/Shanghai,8"),
		playbackV5String(13, "zh_CN"), playbackV5String(22, who.osVersion), playbackV5Num(25, started),
		playbackV5String(30, who.deviceType), playbackV5String(31, who.deviceBrand), playbackV5String(32, who.deviceType),
		playbackV5String(34, who.deviceBrand),
	})
	env := playbackV5Proto([]playbackV5Field{
		playbackV5String(6, "v04.10.03.04-bugfix"), playbackV5String(8, who.channel),
		playbackV5Bytes(12, deviceInfo), playbackV5String(14, who.versionName),
	})
	message := playbackV5Proto([]playbackV5Field{
		playbackV5Bytes(1, playbackV5Magic), playbackV5Num(2, 5),
		playbackV5Num(3, int64(binary.LittleEndian.Uint32(playbackV5Random(4)))),
		playbackV5String(4, "8662"), playbackV5String(5, who.deviceID), playbackV5String(6, "646637794"),
		playbackV5String(7, who.versionName), playbackV5String(8, "v04.10.03-ml-android"),
		playbackV5Num(9, 0x040a0300), playbackV5Bytes(10, flags), playbackV5Num(12, int64(ts)),
		playbackV5Bytes(13, f13), playbackV5Bytes(14, queryHash[:6]),
		playbackV5Bytes(15, playbackV5Proto([]playbackV5Field{
			playbackV5Num(1, 1), playbackV5Num(2, 1), playbackV5Num(3, 1), playbackV5Num(5, 1),
		})),
		playbackV5String(16, nonceText), playbackV5Num(17, int64(ts)), playbackV5String(20, "none"),
		playbackV5Num(21, 312), playbackV5Bytes(23, env),
		playbackV5String(24, `{"cmr":16777216,"cmr2":16777216,"un_h":11,"vpn":0,"kd":0,"dyn":"","do":1,"tk":true}`),
	})
	nonce := binary.LittleEndian.Uint32(playbackV5Random(4))
	sm3Input := make([]byte, 0, 32+4+32)
	sm3Input = append(sm3Input, playbackV5SignKey...)
	sm3Input = append(sm3Input, playbackV5Le32(nonce)...)
	sm3Input = append(sm3Input, playbackV5SignKey...)
	hash := hongguoSM3(sm3Input)
	high := (nonce >> 16) & 255
	seed := playbackV5Le32(^(((high << 11) | (nonce >> 24)) ^ (high >> 5) ^ high))
	transformed := append(append([]byte(nil), flags...), playbackV5Xmxor(message, hash[:])...)
	for left, right := 0, len(transformed)-1; left < right; left, right = left+1, right-1 {
		transformed[left], transformed[right] = transformed[right], transformed[left]
	}
	for index := range transformed {
		transformed[index] ^= seed[(^index)&3]
	}
	check := uint32(0x18000001) | (uint32(queryHash[0]&63) << 14) | (uint32(f13[0]&63) << 8)
	packed := make([]byte, 0, 1+4+4+len(transformed)+2)
	packed = append(packed, 0xca)
	packed = append(packed, playbackV5Random(4)...)
	packed = append(packed, playbackV5Le32(check)...)
	packed = append(packed, transformed...)
	packed = append(packed, byte((nonce>>16)&255), byte((nonce>>24)&255))
	keyHash := md5.Sum(playbackV5SignKey[:16])
	ivHash := md5.Sum(playbackV5SignKey[16:32])
	encrypted, err := playbackV5Carrier(keyHash[:], ivHash[:], packed, ts)
	if err != nil {
		return ""
	}
	prefix := append(playbackV5Le32(5), playbackV5Magic...)
	stamp := playbackV5Le32(ts)
	for index := range prefix {
		prefix[index] ^= stamp[index&3]
	}
	body := append(prefix, byte(nonce&255), byte((nonce>>8)&255), 0, 1)
	body = append(body, encrypted...)
	return base64.StdEncoding.EncodeToString(body)
}

func playbackQueryEscape(text string) string {
	const upperHex = "0123456789ABCDEF"
	var out strings.Builder
	for index := 0; index < len(text); index++ {
		c := text[index]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_', c == '.', c == '~':
			out.WriteByte(c)
		case c == ' ':
			out.WriteByte('+')
		default:
			out.WriteByte('%')
			out.WriteByte(upperHex[c>>4])
			out.WriteByte(upperHex[c&15])
		}
	}
	return out.String()
}

func encodePlaybackQuery(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var out strings.Builder
	for index, key := range keys {
		if index > 0 {
			out.WriteByte('&')
		}
		out.WriteString(playbackQueryEscape(key))
		out.WriteByte('=')
		out.WriteString(playbackQueryEscape(params[key]))
	}
	return out.String()
}

type playbackV5Signed struct {
	URL     string
	Headers map[string]string
}

func signPlaybackV5(base string, values map[string]string, body []byte, nowMs int64) (playbackV5Signed, error) {
	ts := uint32(uint64(nowMs) / 1000)
	hasBody := body != nil
	bodyMD5 := make([]byte, 16)
	var bodyDigest [16]byte
	if hasBody {
		bodyDigest = md5.Sum(body)
		copy(bodyMD5, bodyDigest[:])
	}
	params := make(map[string]string, len(values)+1)
	for key, value := range values {
		params[key] = value
	}
	for offset := 0; offset < 1024; offset++ {
		params["_rticket"] = strconv.FormatInt(nowMs+int64(offset), 10)
		query := encodePlaybackQuery(params)
		queryDigest := hongguoSM3([]byte(query))
		queryHash := queryDigest[:]
		if playbackV5IV(queryHash, bodyMD5, ts)&15 != 12 {
			continue
		}
		who := playbackV5Who{deviceBrand: "HONOR"}
		for _, name := range []string{"device_id", "version_name", "os_version", "device_type", "channel"} {
			value := params[name]
			if value == "" {
				return playbackV5Signed{}, errors.New("播放签名缺少设备字段：" + name)
			}
			switch name {
			case "device_id":
				who.deviceID = value
			case "version_name":
				who.versionName = value
			case "os_version":
				who.osVersion = value
			case "device_type":
				who.deviceType = value
			case "channel":
				who.channel = value
			}
		}
		if brand := params["device_brand"]; brand != "" {
			who.deviceBrand = brand
		}
		f13, err := playbackV5Hash(queryHash, bodyMD5, ts)
		if err != nil {
			continue
		}
		headers := map[string]string{
			"X-Khronos": strconv.FormatUint(uint64(ts), 10),
			"X-Helios":  playbackV5Helios(ts),
			"X-Medusa":  playbackV5Medusa(queryHash, f13, ts, who, nowMs),
		}
		if hasBody {
			headers["X-SS-STUB"] = strings.ToUpper(hex.EncodeToString(bodyDigest[:]))
			headers["Content-Type"] = "application/json; charset=utf-8"
		}
		return playbackV5Signed{URL: base + "?" + query, Headers: headers}, nil
	}
	return playbackV5Signed{}, errors.New("无法在 1024 次 ticket 尝试内生成 V5 播放签名")
}
