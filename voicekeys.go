package main

// RSA key pair for 2026 Tachyon encrypted sessions. The client encrypts its
// handshake blobs (AI/AT/VB/CKA/CIA/CPK) to the public key embedded in the
// patched client; the server decrypts them with the matching private key.
//
// data/voicekeys.json holds both keys in the .NET RSAKeyValue XML format used
// by the Rec Room client patch (VoiceKeyXml) and the Tachyon private-key file.
// It is generated once when absent and never overwritten: a new key pair
// breaks every patched client.

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
)

type voiceKeysFile struct {
	// PublicKey is one-line .NET RSAKeyValue XML with Modulus and Exponent;
	// paste it into VoiceKeyXml in the 2026 client patch.
	PublicKey string `json:"publicKey"`
	// PrivateKey is one-line .NET RSAKeyValue XML with all private fields.
	PrivateKey string `json:"privateKey"`
	Modulus    string `json:"modulus"` // base64 big-endian modulus
	Exponent   int    `json:"exponent"`
}

// voiceKeys is the loaded 2026 RSA key pair; nil disables 2026 sessions.
var voiceKeys *rsa.PrivateKey

func voiceKeysPath() string {
	return filepath.Join(DataDir, "voicekeys.json")
}

func voiceKeyPart(v *big.Int) string {
	if v == nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(v.Bytes())
}

func voiceKeyPublicXML(key *rsa.PublicKey) string {
	return "<RSAKeyValue><Modulus>" + voiceKeyPart(key.N) +
		"</Modulus><Exponent>" + voiceKeyPart(big.NewInt(int64(key.E))) +
		"</Exponent></RSAKeyValue>"
}

func voiceKeyPrivateXML(key *rsa.PrivateKey) string {
	key.Precompute()
	var b strings.Builder
	b.WriteString("<RSAKeyValue><Modulus>")
	b.WriteString(voiceKeyPart(key.N))
	b.WriteString("</Modulus><Exponent>")
	b.WriteString(voiceKeyPart(big.NewInt(int64(key.PublicKey.E))))
	b.WriteString("</Exponent><D>")
	b.WriteString(voiceKeyPart(key.D))
	b.WriteString("</D><P>")
	b.WriteString(voiceKeyPart(key.Primes[0]))
	b.WriteString("</P><Q>")
	b.WriteString(voiceKeyPart(key.Primes[1]))
	b.WriteString("</Q><DP>")
	b.WriteString(voiceKeyPart(key.Precomputed.Dp))
	b.WriteString("</DP><DQ>")
	b.WriteString(voiceKeyPart(key.Precomputed.Dq))
	b.WriteString("</DQ><InverseQ>")
	b.WriteString(voiceKeyPart(key.Precomputed.Qinv))
	b.WriteString("</InverseQ></RSAKeyValue>")
	return b.String()
}

// voiceKeyXMLPart returns one <Tag>base64</Tag> field of an RSAKeyValue XML.
func voiceKeyXMLPart(xml, tag string) (*big.Int, bool) {
	open, closeTag := "<"+tag+">", "</"+tag+">"
	start := strings.Index(xml, open)
	if start < 0 {
		return nil, false
	}
	start += len(open)
	end := strings.Index(xml[start:], closeTag)
	if end < 0 {
		return nil, false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(xml[start : start+end]))
	if err != nil || len(raw) == 0 {
		return nil, false
	}
	return new(big.Int).SetBytes(raw), true
}

func parseVoiceKeyXML(xml string) (*rsa.PrivateKey, error) {
	n, okN := voiceKeyXMLPart(xml, "Modulus")
	e, okE := voiceKeyXMLPart(xml, "Exponent")
	d, okD := voiceKeyXMLPart(xml, "D")
	if !okN || !okE || !okD || !e.IsInt64() || e.Int64() < 3 {
		return nil, errors.New("RSAKeyValue XML missing Modulus/Exponent/D")
	}
	key := &rsa.PrivateKey{
		PublicKey: rsa.PublicKey{N: n, E: int(e.Int64())},
		D:         d,
	}
	if p, okP := voiceKeyXMLPart(xml, "P"); okP {
		if q, okQ := voiceKeyXMLPart(xml, "Q"); okQ {
			key.Primes = []*big.Int{p, q}
			key.Precompute()
		}
	}
	return key, nil
}

func writeVoiceKeysFile(path string, key *rsa.PrivateKey) error {
	f := voiceKeysFile{
		PublicKey:  voiceKeyPublicXML(&key.PublicKey),
		PrivateKey: voiceKeyPrivateXML(key),
		Modulus:    voiceKeyPart(key.PublicKey.N),
		Exponent:   key.PublicKey.E,
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomicChecked(path, append(data, '\n'))
}

// loadOrCreateVoiceKeys reads data/voicekeys.json or generates a new pair when
// the file is missing. It returns the private key (the public key is derived).
func loadOrCreateVoiceKeys() (*rsa.PrivateKey, error) {
	path := voiceKeysPath()
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, err
		}
		fmt.Println("Voice keys not present, Regenerating")
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return nil, err
		}
		if err := writeVoiceKeysFile(path, key); err != nil {
			return nil, err
		}
		fmt.Println("Voice keys saved to data/voicekeys.json")
		return key, nil
	}
	var f voiceKeysFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if strings.Contains(f.PrivateKey, "<RSAKeyValue>") {
		key, err := parseVoiceKeyXML(f.PrivateKey)
		if err != nil {
			return nil, fmt.Errorf("voicekeys.json: %w", err)
		}
		return key, nil
	}
	// Old files used PEM; keep reading them and rewrite the file as XML so the
	// same key pair stays valid for patches while the file moves to the new format.
	block, _ := pem.Decode([]byte(f.PrivateKey))
	if block == nil {
		return nil, errors.New("voicekeys.json: privateKey is not RSAKeyValue XML or PEM")
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		parsed, perr := x509.ParsePKCS8PrivateKey(block.Bytes)
		if perr != nil {
			return nil, fmt.Errorf("voicekeys.json: parse privateKey: %w", perr)
		}
		var ok bool
		key, ok = parsed.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("voicekeys.json: privateKey is not RSA")
		}
	}
	if err := writeVoiceKeysFile(path, key); err != nil {
		fmt.Fprintf(os.Stderr, "voicekeys.json: could not rewrite as XML: %v\n", err)
	} else {
		fmt.Println("Voice keys migrated to RSAKeyValue XML")
	}
	return key, nil
}

// writeFileAtomicChecked is writeFileAtomic without the panic, for the key
// file where a failure should be reported to the caller.
func writeFileAtomicChecked(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
