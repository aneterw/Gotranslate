// Edge TTS 的 Sec-MS-GEC v2 token 生成（CS64-SHA256），1:1 移植自 Python edge-tts。
// 這是微軟端點目前要求的版本；舊版 v1 token 會回 "bad handshake"。
package tts

import (
	"encoding/binary"
	"fmt"
	"math"
	"time"
)

const trustedClientToken = "6A5AA1D4EAFF4E9FB37E23D68491D6F4"

const winEpoch = 11644473600 // 1601-01-01 起算的 unix 秒數

const (
	adjSHA    = 0xC9DC06A7
	adjSigma0 = 0x059C0B80
	adjSigma1 = 0x000B92C0
	csAdj0    = 0xF2F90B1A
	csAdj1    = 0x0B1A0000
	csFactor  = 0x82893933
)

var sha256Initial = [8]uint32{0x6A09E667, 0xBB67AE85, 0x3C6EF372, 0xA54FF53A, 0x510E527F, 0x9B05688C, 0x1F83D9AB, 0x5BE0CD19}
var sha256State0 = [8]uint32{0xFD9FBEA2, 0x91243CE7, 0xBE499094, 0xCD2E1E0A, 0x6C006F49, 0x04BD35AB, 0xFEB0A7E4, 0x03EFFBD2}
var sha256K = [64]uint32{0x428A2F98, 0x71374491, 0xB5C0FBCF, 0xE9B5DBA5, 0x3956C25B, 0x59F111F1, 0x923F82A4, 0xAB1C5ED5, 0xD807AA98, 0x12835B01, 0x243185BE, 0x550C7DC3, 0x72BE5D74, 0x80DEB1FE, 0x9BDC06A7, 0xC19BF174, 0xE49B69C1, 0xEFBE4786, 0x0FC19DC6, 0x240CA1CC, 0x2DE92C6F, 0x4A7484AA, 0x5CB0A9DC, 0x76F988DA, 0x983E5152, 0xA831C66D, 0xB00327C8, 0xBF597FC7, 0xC6E00BF3, 0xD5A79147, 0x06CA6351, 0x14292967, 0x27B70A85, 0x2E1B2138, 0x4D2C6DFC, 0x53380D13, 0x650A7354, 0x766A0ABB, 0x81C2C92E, 0x92722C85, 0xA2BFE8A1, 0xA81A664B, 0xC24B8B70, 0xC76C51A3, 0xD192E819, 0xD6990624, 0xF40E3585, 0x106AA070, 0x19A4C116, 0x1E376C08, 0x2748774C, 0x34B0BCB5, 0x391C0CB3, 0x4ED8AA4A, 0x5B9CCA4F, 0x682E6FF3, 0x748F82EE, 0x78A5636F, 0x84C87814, 0x8CC70208, 0x90BEFFFA, 0xA4506CEB, 0xBEF9A3F7, 0xC67178F2}
var sha256Schedule = [14]uint32{0xEB24BF9E, 0x1558691F, 0xA0C09EE2, 0x0CFA32BA, 0xA622EE8C, 0xD1DD9491, 0xC0DD25A0, 0xF9E70AB6, 0xF0C31573, 0x7058CE4E, 0x7188E606, 0x00E5AB33, 0xD258B060, 0x72766564}
var cs64Coefficients = [14]struct{ co, off uint32 }{
	{0xE82E91B1, 0xB32700D0}, {0x44DE24C6, 0x88DFF51D}, {0x3BEB65BC, 0x29514038}, {0xC89C5933, 0xB328CBDF},
	{0x8D1EC211, 0xD405B4D5}, {0x314EF5D5, 0x26E55F3C}, {0xE92491B1, 0x607801C6}, {0xF0A5B9D5, 0x82B2C1FB},
	{0x06064CF3, 0xFA51A3DA}, {0xDA79FA60, 0x207CC464}, {0xBED20560, 0x3C3C74F3}, {0x89F9C9F8, 0xD2D14B61},
	{0x35FA38C6, 0xBB04A2C1}, {0xCB49E3C6, 0xC5626167},
}

func rol16(v uint32) uint32 { return v<<16 | v>>16 }

func sigma0(v uint32) uint32 { return (v >> 7) ^ (v << 25) ^ (v >> 18) ^ (v << 14) ^ (v >> 3) }

func sigma1(v uint32) uint32 { return (v >> 17) ^ (v << 15) ^ (v >> 19) ^ (v << 13) ^ (v >> 10) }

func r2(v uint32) uint32  { return uint32((uint64(v) * 0x100000001) >> 2) }
func r6(v uint32) uint32  { return uint32((uint64(v) * 0x100000001) >> 6) }
func r11(v uint32) uint32 { return uint32((uint64(v) * 0x100000001) >> 11) }
func r13(v uint32) uint32 { return uint32((uint64(v) * 0x100000001) >> 13) }
func r22(v uint32) uint32  { return uint32((uint64(v) * 0x100000001) >> 22) }
func r25(v uint32) uint32  { return uint32((uint64(v) * 0x100000001) >> 25) }

func sha256BlockConsts() [64]uint32 {
	k := sha256K
	k[14] = adjSHA
	return k
}

func rounds(st *[8]uint32, k *[64]uint32, blk [64]uint32, first int) {
	aligned := first
	if aligned%8 != 0 {
		aligned += (8 - aligned%8) % 8
	}
	if aligned > 64 {
		aligned = 64
	}
	for i := first; i < aligned; i++ {
		oa, ob, oc, od, oe, of, og := st[0], st[1], st[2], st[3], st[4], st[5], st[6]
		t1 := st[7] + (r6(oe) ^ r11(oe) ^ r25(oe)) + (og ^ (oe & (of ^ og))) + k[i] + blk[i]
		t2 := (r2(oa) ^ r13(oa) ^ r22(oa)) + ((oa & ob) | (oc & (oa | ob)))
		st[0] = t1 + t2
		st[1] = oa
		st[2] = ob
		st[3] = oc
		st[4] = od + t1
		st[5] = oe
		st[6] = of
		st[7] = og
	}
	for i := aligned; i < 64; i += 8 {
		a, b, c, d, e, f, g, h := st[0], st[1], st[2], st[3], st[4], st[5], st[6], st[7]
		t1 := h + (r6(e) ^ r11(e) ^ r25(e)) + (g ^ (e & (f ^ g))) + k[i] + blk[i]
		t2 := (r2(a) ^ r13(a) ^ r22(a)) + ((a & b) | (c & (a | b)))
		d = d + t1
		h = t1 + t2
		t1 = g + (r6(d) ^ r11(d) ^ r25(d)) + (f ^ (d & (e ^ f))) + k[i+1] + blk[i+1]
		t2 = (r2(h) ^ r13(h) ^ r22(h)) + ((h & a) | (b & (h | a)))
		c = c + t1
		g = t1 + t2
		t1 = f + (r6(c) ^ r11(c) ^ r25(c)) + (e ^ (c & (d ^ e))) + k[i+2] + blk[i+2]
		t2 = (r2(g) ^ r13(g) ^ r22(g)) + ((g & h) | (a & (g | h)))
		b = b + t1
		f = t1 + t2
		t1 = e + (r6(b) ^ r11(b) ^ r25(b)) + (d ^ (b & (c ^ d))) + k[i+3] + blk[i+3]
		t2 = (r2(f) ^ r13(f) ^ r22(f)) + ((f & g) | (h & (f | g)))
		a = a + t1
		e = t1 + t2
		t1 = d + (r6(a) ^ r11(a) ^ r25(a)) + (c ^ (a & (b ^ c))) + k[i+4] + blk[i+4]
		t2 = (r2(e) ^ r13(e) ^ r22(e)) + ((e & f) | (g & (e | f)))
		h = h + t1
		d = t1 + t2
		t1 = c + (r6(h) ^ r11(h) ^ r25(h)) + (b ^ (h & (a ^ b))) + k[i+5] + blk[i+5]
		t2 = (r2(d) ^ r13(d) ^ r22(d)) + ((d & e) | (f & (d | e)))
		g = g + t1
		c = t1 + t2
		t1 = b + (r6(g) ^ r11(g) ^ r25(g)) + (a ^ (g & (h ^ a))) + k[i+6] + blk[i+6]
		t2 = (r2(c) ^ r13(c) ^ r22(c)) + ((c & d) | (e & (c | d)))
		f = f + t1
		b = t1 + t2
		t1 = a + (r6(f) ^ r11(f) ^ r25(f)) + (h ^ (f & (g ^ h))) + k[i+7] + blk[i+7]
		t2 = (r2(b) ^ r13(b) ^ r22(b)) + ((b & c) | (d & (b | c)))
		e = e + t1
		a = t1 + t2
		st[0], st[1], st[2], st[3], st[4], st[5], st[6], st[7] = a, b, c, d, e, f, g, h
	}
}

func sha256Init(salt []byte) [8]uint32 {
	words := make([]uint32, 31)
	words[14] = binary.BigEndian.Uint32(append([]byte{0}, salt[0], salt[1], salt[2]))
	words[15] = binary.BigEndian.Uint32(salt[3:7])
	for i := 16; i <= 29; i++ {
		val := sha256Schedule[i-16]
		if i == 16 {
			val += sigma1(words[i-2]) ^ adjSigma1
		} else {
			val += sigma1(words[i-2])
		}
		if i-7 >= 14 {
			val += words[i-7]
		}
		if i-15 >= 14 {
			if i == 29 {
				val += sigma0(words[i-15]) ^ adjSigma0
			} else {
				val += sigma0(words[i-15])
			}
		}
		words[i] = val
	}
	words[30] = sigma1(words[28]) + words[23] + sigma0(words[15]) + words[14] + adjSHA - sha256K[14]

	var blk [64]uint32
	for i := 31; i < 64; i++ {
		x, y := words[i-2], words[i-15]
		w := sigma1(x) + words[i-7] + sigma0(y) + words[i-16]
		words = append(words, w)
		blk[i] = w
	}
	for i := 14; i <= 30; i++ {
		blk[i] = words[i]
	}

	st := sha256State0
	blkK := sha256BlockConsts()
	rounds(&st, &blkK, blk, 14)

	var out [8]uint32
	for i := range out {
		out[i] = sha256Initial[i] + st[i]
	}
	return out
}

func sha256Digest(data []byte) [32]byte {
	if len(data) < 7 {
		panic("token salt must contain at least seven bytes")
	}
	length := 57 + len(data)
	padded := make([]byte, 0, len(data)+48)
	padded = append(padded, data[7:]...)
	padded = append(padded, 0x80)
	mod := (55 - length) % 64
	if mod < 0 {
		mod += 64
	}
	padded = append(padded, make([]byte, mod)...)
	var lb [8]byte
	binary.BigEndian.PutUint64(lb[:], uint64(length)*8)
	padded = append(padded, lb[:]...)

	state := sha256Init(data[:7])
	for off := 0; off < len(padded); off += 64 {
		var blk [64]uint32
		for i := 0; i < 16; i++ {
			blk[i] = binary.BigEndian.Uint32(padded[off+i*4:])
		}
		for j := 16; j < 64; j++ {
			x, y := blk[j-2], blk[j-15]
			blk[j] = sigma1(x) + blk[j-7] + sigma0(y) + blk[j-16]
		}
		prev := state
		rounds(&state, &sha256K, blk, 0)
		for i := 0; i < 8; i++ {
			state[i] = prev[i] + state[i]
		}
	}
	var out [32]byte
	for i := 0; i < 8; i++ {
		binary.BigEndian.PutUint32(out[i*4:], state[i])
	}
	return out
}

func wordsLE4Even(data []byte) []uint32 {
	padded := make([]byte, (len(data)+3)&^3)
	copy(padded, data)
	n := len(padded) / 4
	words := make([]uint32, n)
	for i := 0; i < n; i++ {
		words[i] = binary.LittleEndian.Uint32(padded[i*4:])
	}
	if n%2 == 1 {
		words = append(words, 0)
	}
	return words
}

func cs64Digest(data []byte, digest [32]byte) (uint32, uint32) {
	keyA := binary.LittleEndian.Uint32(digest[:4]) | 1
	keyB := binary.LittleEndian.Uint32(digest[4:8]) | 1
	factors := [2]uint32{keyA * csFactor, keyB * csFactor}

	terms := make([]uint32, 0, 16+len(data))
	offsets := make([]uint32, 0, 16+len(data))
	for i, c := range cs64Coefficients {
		terms = append(terms, c.co*factors[i%2])
		offsets = append(offsets, c.off)
	}
	for i, w := range wordsLE4Even(append([]byte{0}, data...)) {
		var term, off uint32
		if i%2 == 0 {
			term = w * keyA
			off = rol16(w) * 0xEF0569FB
		} else {
			term = w * keyB
			off = rol16(w) * 0xC31713DB
		}
		if i == 0 {
			term += csAdj0 * factors[0]
			off += csAdj1
		}
		terms = append(terms, term)
		offsets = append(offsets, off)
	}

	var swapAcc, swapLast, acc, state uint32
	for i := 0; i < len(terms); i += 2 {
		x, y := terms[i], terms[i+1]
		t := rol16(offsets[i] + x)
		q := t * 0x76F50F34
		swapAcc += rol16(q)*0xC3EFEA97 + q
		t = rol16(offsets[i+1] + y)
		q = t * 0x1881CE3C
		swapLast = rol16(q)*0x35BD1EC9 + q
		swapAcc += swapLast

		state = state*keyA + x
		state = rol16(state) * 0xCF98B111
		state = rol16(state) * 0x87085B9F
		state = rol16(state) * 0x12CEB96D
		state = rol16(state) * 0x257E1D83
		acc += state
		t = state*keyB + y
		t = rol16(t) * 0xA27416F5
		t = rol16(t) * 0xD38396FF
		state = rol16(rol16(t)*0x7C932B89) * 0xBFA49F69
		acc += state
	}
	return swapLast ^ state, swapAcc ^ acc
}

// generateSecMSGecV2 生成 v2 Sec-MS-GEC token。
func generateSecMSGecV2(unixSeconds float64) string {
	ticks := unixSeconds + winEpoch
	ticks -= math.Mod(ticks, 300)
	ticks *= 1e9 / 100
	strToHash := fmt.Sprintf("%d%s", int64(ticks), trustedClientToken)
	data := []byte(strToHash)
	digest := sha256Digest(data)
	lo, hi := cs64Digest(data, digest)
	var cs [8]byte
	binary.LittleEndian.PutUint32(cs[0:4], lo)
	binary.LittleEndian.PutUint32(cs[4:8], hi)
	return fmt.Sprintf("%X-%X", cs, digest)
}

// generateSecMSGec 回傳當下的 token。
func generateSecMSGec() string {
	return generateSecMSGecV2(float64(time.Now().UTC().Unix()))
}
