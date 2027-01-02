package main

// 2026 Tachyon cryptography: RSA/AES handshake decryption and the Rabbit
// datagram cipher. Ported from the MIT-licensed Tachyon server
// (src/session_crypto.cpp, Copyright (c) 2026 djdevin).

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// voice2026VB is the constant verification blob (decrypted VB) of the
// 20260323.14 client.
var voice2026VB = []byte{0x19, 0x32, 0xc5, 0x68, 0x80, 0x28, 0x9e, 0x22, 0xca, 0xa8, 0x71, 0x09, 0x14, 0x88, 0x5c, 0x1b}

type voice2026Auth struct {
	account      string
	token        string
	key          [32]byte // transport key CKA XOR B
	encryptedKey []byte   // KT: key B RSA-encrypted to the client's public key
}

// --- JSON members (unique keys, string/integer values) ---

func jsonDepth(raw []byte) int {
	depth, maxDepth := 0, 0
	inStr, esc := false, false
	for _, c := range raw {
		if inStr {
			if esc {
				esc = false
			} else if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{', '[':
			depth++
			if depth > maxDepth {
				maxDepth = depth
			}
		case '}', ']':
			depth--
		}
	}
	return maxDepth
}

// jsonStringMembers parses one JSON object and returns its string and integer
// members as strings. Duplicate keys and nesting deeper than 16 are rejected.
// Every name in required must be present as a string.
func jsonStringMembers(text string, required ...string) (map[string]string, error) {
	if len(text) == 0 || len(text) > 65536 {
		return nil, errors.New("json size")
	}
	if jsonDepth([]byte(text)) > 16 {
		return nil, errors.New("json nesting too deep")
	}
	dec := json.NewDecoder(strings.NewReader(text))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, errors.New("json object required")
	}
	out := map[string]string{}
	seen := map[string]bool{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := kt.(string)
		if !ok {
			return nil, errors.New("json key")
		}
		if seen[key] {
			return nil, errors.New("json duplicate key")
		}
		seen[key] = true
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 {
			continue
		}
		switch {
		case trimmed[0] == '"':
			var s string
			if err := json.Unmarshal(trimmed, &s); err != nil {
				return nil, err
			}
			out[key] = s
		case trimmed[0] == '-' || (trimmed[0] >= '0' && trimmed[0] <= '9'):
			var n json.Number
			d2 := json.NewDecoder(bytes.NewReader(trimmed))
			d2.UseNumber()
			if err := d2.Decode(&n); err != nil {
				return nil, err
			}
			out[key] = n.String()
		}
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	for _, key := range required {
		if _, ok := seen[key]; !ok {
			return nil, fmt.Errorf("json field %q required", key)
		}
		if _, ok := out[key]; !ok {
			return nil, fmt.Errorf("json field %q must be a string", key)
		}
	}
	return out, nil
}

// --- base64 ---

func decodeVoiceB64(s string) ([]byte, error) {
	clean := strings.Map(func(r rune) rune {
		switch r {
		case '=', '\n', '\r', ' ', '\t':
			return -1
		}
		return r
	}, s)
	if clean == "" {
		return nil, errors.New("empty base64")
	}
	if b, err := base64.RawStdEncoding.DecodeString(clean); err == nil {
		return b, nil
	}
	return base64.StdEncoding.DecodeString(clean)
}

// --- AES-CBC ---

func aesCBCDecrypt(key, iv, data []byte, stripPadding bool) ([]byte, error) {
	if len(key) != 16 && len(key) != 24 && len(key) != 32 {
		return nil, errors.New("aes key size")
	}
	if len(iv) != 16 {
		return nil, errors.New("aes iv size")
	}
	if len(data) == 0 || len(data)%16 != 0 {
		return nil, errors.New("aes data size")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
	if stripPadding {
		pad := int(out[len(out)-1])
		if pad == 0 || pad > aes.BlockSize || pad > len(out) {
			return nil, errors.New("aes padding")
		}
		for _, b := range out[len(out)-pad:] {
			if int(b) != pad {
				return nil, errors.New("aes padding")
			}
		}
		out = out[:len(out)-pad]
	}
	return out, nil
}

// --- RSA / PUBLICKEYBLOB ---

func rsaDecryptAny(key *rsa.PrivateKey, ct []byte) ([]byte, error) {
	if key == nil || len(ct) != key.Size() {
		return nil, errors.New("rsa auth decryption failed")
	}
	if out, err := rsa.DecryptPKCS1v15(rand.Reader, key, ct); err == nil {
		return out, nil
	}
	if out, err := rsa.DecryptOAEP(sha1.New(), rand.Reader, key, ct, nil); err == nil {
		return out, nil
	}
	return nil, errors.New("rsa auth decryption failed")
}

func parseCSPPublicKey(blob []byte) (*rsa.PublicKey, error) {
	if len(blob) < 20 || blob[0] != 6 || blob[1] != 2 || blob[2] != 0 || blob[3] != 0 ||
		binary.LittleEndian.Uint32(blob[4:]) != 0xa400 || binary.LittleEndian.Uint32(blob[8:]) != 0x31415352 {
		return nil, errors.New("invalid client PUBLICKEYBLOB")
	}
	bits := binary.LittleEndian.Uint32(blob[12:])
	exp := binary.LittleEndian.Uint32(blob[16:])
	if bits < 1024 || bits > 4096 || bits%8 != 0 || len(blob) != 20+int(bits/8) || exp < 3 || exp%2 == 0 {
		return nil, errors.New("invalid CSP RSA parameters")
	}
	modLE := blob[20:]
	modBE := make([]byte, len(modLE))
	for i := range modLE {
		modBE[len(modLE)-1-i] = modLE[i]
	}
	return &rsa.PublicKey{N: new(big.Int).SetBytes(modBE), E: int(exp)}, nil
}

// decryptVoice2026 decrypts the 20260323.14 ConnectionData JSON envelope:
// RSA blobs CKA/CIA/VB, the AES-CBC token AT and the AES-CBC chained CPK,
// then mints the session key B and the transport key CKA XOR B.
func decryptVoice2026(key *rsa.PrivateKey, jsonText string) (*voice2026Auth, error) {
	if key == nil {
		return nil, errors.New("no voice key")
	}
	fields, err := jsonStringMembers(jsonText, "AI", "AT", "VB", "CKA", "CIA", "CPK")
	if err != nil {
		return nil, err
	}
	a := &voice2026Auth{account: fields["AI"]}
	if len(a.account) == 0 || len(a.account) > 10 {
		return nil, errors.New("invalid account")
	}
	for _, c := range a.account {
		if c < '0' || c > '9' {
			return nil, errors.New("invalid account")
		}
	}
	decRSAB64 := func(name string) ([]byte, error) {
		raw, err := decodeVoiceB64(fields[name])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		return rsaDecryptAny(key, raw)
	}
	cka, err := decRSAB64("CKA")
	if err != nil {
		return nil, err
	}
	cia, err := decRSAB64("CIA")
	if err != nil {
		return nil, err
	}
	vb, err := decRSAB64("VB")
	if err != nil {
		return nil, err
	}
	if len(cka) != 32 || len(cia) != 16 || !bytes.Equal(vb, voice2026VB) {
		return nil, errors.New("invalid auth key/verification")
	}
	at, err := decodeVoiceB64(fields["AT"])
	if err != nil {
		return nil, err
	}
	cpk, err := decodeVoiceB64(fields["CPK"])
	if err != nil {
		return nil, err
	}
	if len(at) < 16 || len(at)%16 != 0 {
		return nil, errors.New("invalid token ciphertext")
	}
	plain, err := aesCBCDecrypt(cka, cia, at, true)
	if err != nil {
		return nil, errors.New("invalid AES auth/CPK chain")
	}
	publicBlob, err := aesCBCDecrypt(cka, at[len(at)-16:], cpk, true)
	if err != nil {
		return nil, errors.New("invalid AES auth/CPK chain")
	}
	authFields, err := jsonStringMembers(string(plain), "accessToken")
	if err != nil {
		return nil, err
	}
	if authFields["accountId"] != a.account || authFields["accessToken"] == "" {
		return nil, errors.New("encrypted account mismatch")
	}
	a.token = authFields["accessToken"]
	clientPub, err := parseCSPPublicKey(publicBlob)
	if err != nil {
		return nil, err
	}
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, errors.New("key RNG failed")
	}
	encrypted, err := rsa.EncryptPKCS1v15(rand.Reader, clientPub, b[:])
	if err != nil {
		return nil, errors.New("client key encryption failed")
	}
	a.encryptedKey = encrypted
	for i := 0; i < 32; i++ {
		a.key[i] = cka[i] ^ b[i]
	}
	return a, nil
}

// --- Rabbit stream cipher (the Rec Room packet layer) ---

func rabbitTransform(data, key, iv []byte) {
	if len(key) < 16 || len(iv) != 8 {
		return
	}
	var x, c [8]uint32
	var k [4]uint32
	for i := 0; i < 4; i++ {
		k[i] = binary.LittleEndian.Uint32(key[i*4:])
	}
	for i := 0; i < 8; i++ {
		h := i / 2
		if i%2 == 0 {
			x[i] = k[h]
			c[i] = rotl32(k[(h+2)&3], 16)
		} else {
			x[i] = (k[(h+3)&3] << 16) | (k[(h+2)&3] >> 16)
			c[i] = (k[h] & 0xffff0000) | (k[(h+1)&3] & 0xffff)
		}
	}
	add := [8]uint32{0x4d34d34d, 0xd34d34d3, 0x34d34d34, 0x4d34d34d, 0xd34d34d3, 0x34d34d34, 0x4d34d34d, 0xd34d34d3}
	var carry uint32
	next := func() {
		var g [8]uint32
		for i := 0; i < 8; i++ {
			sum := uint64(c[i]) + uint64(add[i]) + uint64(carry)
			c[i] = uint32(sum)
			carry = uint32(sum >> 32)
			v := uint64(x[i] + c[i])
			square := v * v
			g[i] = uint32(square) ^ uint32(square>>32)
		}
		for i := 0; i < 8; i++ {
			if i%2 == 0 {
				x[i] = g[i] + rotl32(g[(i+7)&7], 16) + rotl32(g[(i+6)&7], 16)
			} else {
				x[i] = g[i] + rotl32(g[(i+7)&7], 8) + g[(i+6)&7]
			}
		}
	}
	for i := 0; i < 4; i++ {
		next()
	}
	for i := 0; i < 8; i++ {
		c[i] ^= x[(i+4)&7]
	}
	low := binary.LittleEndian.Uint32(iv[0:])
	high := binary.LittleEndian.Uint32(iv[4:])
	mix := [4]uint32{low, (high & 0xffff0000) | (low >> 16), high, (high << 16) | (low & 0xffff)}
	for i := 0; i < 8; i++ {
		c[i] ^= mix[i&3]
	}
	for i := 0; i < 4; i++ {
		next()
	}
	block := func(offset, n int) {
		var b [16]byte
		for i := 0; i < 4; i++ {
			v := x[i*2] ^ (x[(i*2+5)&7] >> 16) ^ (x[(i*2+3)&7] << 16)
			for j := 0; j < 4; j++ {
				b[i*4+j] = byte(v >> (j * 8))
			}
		}
		for i := 0; i < n; i++ {
			data[offset+i] ^= b[i]
		}
	}
	offset := 0
	for len(data)-offset >= 16 {
		next()
		block(offset, 16)
		offset += 16
	}
	if offset < len(data) {
		block(offset, len(data)-offset)
	}
}
