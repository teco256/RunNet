package main

import (
	"bytes"
	"compress/zlib"
	"crypto"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"math/big"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const imgCacheControl = "public, max-age=31536000, immutable"
const imgDefaultImageKey = "missing.jpg"
const imgSharecameraPrefix = "sharecamera/"
const imgMaxImageBytes = 8 * 1024 * 1024
const imgMaxImagePixels = 16000000

// imgTransformMu mirrors python _TRANSFORM_LOCK = threading.Semaphore(1):
// only one Pillow-style transform at a time.
var imgTransformMu sync.Mutex

const imgEmergencyJPEGB64 = "/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAgGBgcGBQgHBwcJCQgKDBQNDAsLDBkSEw8UHRof" +
	"Hh0aHBwgJC4nICIsIxwcKDcpLDAxNDQ0Hyc5PTgyPC4zNDL/2wBDAQkJCQwLDBgNDRgyIRwh" +
	"MjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjL/wAAR" +
	"CAABAAEDASIAAhEBAxEB/8QAHwAAAQUBAQEBAQEAAAAAAAAAAAECAwQFBgcICQoL/8QAtRAA" +
	"AgEDAwIEAwUFBAQAAAF9AQIDAAQRBRIhMUEGE1FhByJxFDKBkaEII0KxwRVS0fAkM2JyggkK" +
	"FhcYGRolJicoKSo0NTY3ODk6Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqDhIWG" +
	"h4iJipKTlJWWl5iZmqKjpKWmp6ipqrKztLW2t7i5usLDxMXGx8jJytLT1NXW19jZ2uHi4+Tl" +
	"5ufo6erx8vP09fb3+Pn6/8QAHwEAAwEBAQEBAQEBAQAAAAAAAAECAwQFBgcICQoL/8QAtREA" +
	"AgECBAQDBAcFBAQAAQJ3AAECAxEEBSExBhJBUQdhcRMiMoEIFEKRobHBCSMzUvAVYnLRChYk" +
	"NOEl8RcYGRomJygpKjU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6goOE" +
	"hYaHiImKkpOUlZaXmJmaoqOkpaanqKmqsrO0tba3uLm6wsPExcbHyMnK0tPU1dbX2Nna4uPk" +
	"5ebn6Onq8vP09fb3+Pn6/9oADAMBAAIRAxEAPwD2GiiirJP/2Q=="

var imgEmergencyJPEG = imgDecodeEmergencyJPEG()

func imgDecodeEmergencyJPEG() []byte {
	decoded, err := base64.StdEncoding.DecodeString(imgEmergencyJPEGB64)
	if err != nil {
		return nil
	}
	return decoded
}

func imgEnvFlag(name string) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	switch v {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func imgParseDimension(value string) (int, bool) {
	if value == "" {
		return 0, false
	}
	dimension, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, false
	}
	switch dimension {
	case 64, 128, 256, 512, 1024:
		return dimension, true
	}
	return 0, false
}

func imgGuessImageType(hint string) string {
	ext := filepath.Ext(hint)
	if ext == "" {
		return ""
	}
	return mime.TypeByExtension(strings.ToLower(ext))
}

func imgSniffContentType(payload []byte, hint string) string {
	if bytes.HasPrefix(payload, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return "image/png"
	}
	if bytes.HasPrefix(payload, []byte{0xff, 0xd8, 0xff}) {
		return "image/jpeg"
	}
	if bytes.HasPrefix(payload, []byte("GIF8")) {
		return "image/gif"
	}
	if len(payload) >= 12 && string(payload[:4]) == "RIFF" && string(payload[8:12]) == "WEBP" {
		return "image/webp"
	}
	guessed := imgGuessImageType(hint)
	if guessed != "" && strings.HasPrefix(guessed, "image/") {
		return guessed
	}
	return "image/jpeg"
}

func imgStaticKey(key string) string {
	if strings.HasPrefix(key, imgSharecameraPrefix) {
		return key
	}
	return "img/" + key
}

func imgLastSegment(s string) string {
	if idx := strings.LastIndex(s, "/"); idx >= 0 {
		return s[idx+1:]
	}
	return s
}

// imgQuoteSafeEmpty mirrors urllib.parse.quote(name, safe="").
func imgQuoteSafeEmpty(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '.' || ch == '-' || ch == '~' {
			b.WriteByte(ch)
		} else {
			fmt.Fprintf(&b, "%%%02X", ch)
		}
	}
	return b.String()
}

func imgR2BaseURL() string {
	base, present := os.LookupEnv("R2_BASE_URL")
	if !present {
		base = "https://r2.rec.run"
	}
	return strings.TrimRight(base, "/")
}

func imgR2ImageURL(key string) string {
	name := imgLastSegment(key)
	return imgR2BaseURL() + "/" + imgQuoteSafeEmpty(name)
}

func imgWriteStaticSafe(key string, payload []byte) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	WriteStatic(key, payload)
	return true
}

func imgFetchR2Image(key string) ([]byte, string, bool) {
	url := imgR2ImageURL(key)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, "", false
	}
	req.Header.Set("Accept", "image/*,*/*;q=0.8")
	req.Header.Set("User-Agent", UAString)
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, "", false
	}
	if resp.ContentLength > imgMaxImageBytes {
		return nil, "", false
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, imgMaxImageBytes+1))
	if err != nil {
		return nil, "", false
	}
	if len(payload) == 0 || len(payload) > imgMaxImageBytes {
		return nil, "", false
	}
	contentType := imgSniffContentType(payload, key)
	if !strings.HasPrefix(contentType, "image/") {
		return nil, "", false
	}
	imgWriteStaticSafe(imgStaticKey(key), payload)
	return payload, contentType, true
}

func imgResolveImage(key string) ([]byte, string) {
	if static, ok := ReadStatic(imgStaticKey(key)); ok {
		return static, imgSniffContentType(static, key)
	}
	filename := imgLastSegment(key)
	var storedPayload []byte
	var declared string
	var found bool
	if strings.Contains(filename, ".") {
		storedPayload, declared, found = ReadBlob("img", key)
	} else {
		storedPayload, declared, found = ReadBlob("cdn", "image/"+key)
		if !found {
			storedPayload, declared, found = ReadBlob("cdn", "room/"+key)
		}
	}
	if found {
		hint := declared
		if hint == "" {
			hint = key
		}
		return storedPayload, imgSniffContentType(storedPayload, hint)
	}
	if payload, contentType, ok := imgFetchR2Image(key); ok {
		return payload, contentType
	}
	if fallback, ok := ReadStatic(imgStaticKey(imgDefaultImageKey)); ok {
		return fallback, "image/jpeg"
	}
	return imgEmergencyJPEG, "image/jpeg"
}

// ---------- image transform (Pillow stand-in) ----------

func imgPyRound(v float64) int {
	return int(math.RoundToEven(v))
}

func imgToNRGBA(src image.Image) *image.NRGBA {
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	dst := image.NewNRGBA(image.Rectangle{Min: image.Point{X: 0, Y: 0}, Max: image.Point{X: w, Y: h}})
	for y := 0; y < h; y++ {
		srcY := bounds.Min.Y + y
		for x := 0; x < w; x++ {
			dst.Set(x, y, src.At(bounds.Min.X+x, srcY))
		}
	}
	return dst
}

func imgCropNRGBA(src *image.NRGBA, left int, top int, width int, height int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rectangle{Min: image.Point{X: 0, Y: 0}, Max: image.Point{X: width, Y: height}})
	for y := 0; y < height; y++ {
		srcOff := (top+y)*src.Stride + left*4
		dstOff := y * dst.Stride
		copy(dst.Pix[dstOff:dstOff+width*4], src.Pix[srcOff:srcOff+width*4])
	}
	return dst
}

func imgCloneNRGBA(src *image.NRGBA) *image.NRGBA {
	dst := image.NewNRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}

type imgWeight struct {
	Idx int
	W   float64
}

func imgSinc(x float64) float64 {
	if x == 0 {
		return 1
	}
	return math.Sin(math.Pi*x) / (math.Pi * x)
}

func imgLanczos3(x float64) float64 {
	if x <= -3 || x >= 3 {
		return 0
	}
	return imgSinc(x) * imgSinc(x/3)
}

// imgLanczosWeights builds per-output-pixel source weights for a Lanczos-3
// separable resize, widening the kernel when downscaling (anti-aliasing),
// matching Pillow's Resampling.LANCZOS behaviour closely (not bit-exactly).
func imgLanczosWeights(srcSize int, dstSize int) [][]imgWeight {
	out := make([][]imgWeight, dstSize)
	if srcSize == dstSize {
		for i := 0; i < dstSize; i++ {
			out[i] = []imgWeight{{Idx: i, W: 1}}
		}
		return out
	}
	scale := float64(srcSize) / float64(dstSize)
	filterScale := scale
	if filterScale < 1 {
		filterScale = 1
	}
	support := 3 * filterScale
	for i := 0; i < dstSize; i++ {
		center := (float64(i)+0.5)*scale - 0.5
		start := int(math.Ceil(center - support))
		end := int(math.Floor(center + support))
		if start < 0 {
			start = 0
		}
		if end > srcSize-1 {
			end = srcSize - 1
		}
		var weights []imgWeight
		sum := 0.0
		for j := start; j <= end; j++ {
			d := (float64(j) - center) / filterScale
			w := imgLanczos3(d)
			if w != 0 {
				weights = append(weights, imgWeight{Idx: j, W: w})
				sum += w
			}
		}
		if len(weights) == 0 || sum == 0 {
			idx := int(math.Floor(center + 0.5))
			if idx < 0 {
				idx = 0
			}
			if idx > srcSize-1 {
				idx = srcSize - 1
			}
			out[i] = []imgWeight{{Idx: idx, W: 1}}
			continue
		}
		for k := range weights {
			weights[k].W /= sum
		}
		out[i] = weights
	}
	return out
}

func imgClampRound(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

func imgResizeLanczos(src *image.NRGBA, dstW int, dstH int) *image.NRGBA {
	srcW := src.Bounds().Dx()
	srcH := src.Bounds().Dy()
	if dstW == srcW && dstH == srcH {
		return imgCloneNRGBA(src)
	}
	var horiz *image.NRGBA
	if dstW != srcW {
		weightsX := imgLanczosWeights(srcW, dstW)
		horiz = image.NewNRGBA(image.Rectangle{Min: image.Point{X: 0, Y: 0}, Max: image.Point{X: dstW, Y: srcH}})
		for y := 0; y < srcH; y++ {
			srcRow := y * src.Stride
			dstRow := y * horiz.Stride
			for x := 0; x < dstW; x++ {
				var r, g, b, a float64
				for _, wt := range weightsX[x] {
					off := srcRow + wt.Idx*4
					r += float64(src.Pix[off]) * wt.W
					g += float64(src.Pix[off+1]) * wt.W
					b += float64(src.Pix[off+2]) * wt.W
					a += float64(src.Pix[off+3]) * wt.W
				}
				doff := dstRow + x*4
				horiz.Pix[doff] = imgClampRound(r)
				horiz.Pix[doff+1] = imgClampRound(g)
				horiz.Pix[doff+2] = imgClampRound(b)
				horiz.Pix[doff+3] = imgClampRound(a)
			}
		}
	} else {
		horiz = imgCloneNRGBA(src)
	}
	if dstH == srcH {
		return horiz
	}
	weightsY := imgLanczosWeights(srcH, dstH)
	dst := image.NewNRGBA(image.Rectangle{Min: image.Point{X: 0, Y: 0}, Max: image.Point{X: dstW, Y: dstH}})
	for y := 0; y < dstH; y++ {
		dstRow := y * dst.Stride
		for x := 0; x < dstW; x++ {
			var r, g, b, a float64
			for _, wt := range weightsY[y] {
				off := wt.Idx*horiz.Stride + x*4
				r += float64(horiz.Pix[off]) * wt.W
				g += float64(horiz.Pix[off+1]) * wt.W
				b += float64(horiz.Pix[off+2]) * wt.W
				a += float64(horiz.Pix[off+3]) * wt.W
			}
			doff := dstRow + x*4
			dst.Pix[doff] = imgClampRound(r)
			dst.Pix[doff+1] = imgClampRound(g)
			dst.Pix[doff+2] = imgClampRound(b)
			dst.Pix[doff+3] = imgClampRound(a)
		}
	}
	return dst
}

func imgNRGBAToGray(src *image.NRGBA) *image.Gray {
	w := src.Bounds().Dx()
	h := src.Bounds().Dy()
	dst := image.NewGray(image.Rectangle{Min: image.Point{X: 0, Y: 0}, Max: image.Point{X: w, Y: h}})
	for y := 0; y < h; y++ {
		srcRow := y * src.Stride
		dstRow := y * dst.Stride
		for x := 0; x < w; x++ {
			dst.Pix[dstRow+x] = src.Pix[srcRow+x*4]
		}
	}
	return dst
}

// imgTransform mirrors cdn img.py _transform: centre-crop/resize; PNG stays
// PNG, every other source becomes JPEG (Pillow defaults: JPEG quality 75).
// Note Pillow can also decode WebP/BMP/TIFF; Go stdlib cannot, so those
// sources error here and the caller serves the original untouched (the
// python failure path). Go's JPEG encoder also differs byte-for-byte from
// Pillow/libjpeg, so transformed JPEGs are visually equivalent, not identical.
func imgTransform(payload []byte, width *int, height *int, cropSquare bool) ([]byte, string, error) {
	if len(payload) > imgMaxImageBytes {
		return nil, "", errors.New("image source too large")
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(payload))
	if err != nil {
		return nil, "", err
	}
	if config.Width <= 0 || config.Height <= 0 {
		return nil, "", errors.New("invalid image dimensions")
	}
	if config.Height > imgMaxImagePixels/config.Width {
		return nil, "", errors.New("image source has too many pixels")
	}
	srcImg, decodedFormat, err := image.Decode(bytes.NewReader(payload))
	if err != nil {
		return nil, "", err
	}
	if decodedFormat != "" {
		format = decodedFormat
	}
	_, isGray := srcImg.(*image.Gray)
	if _, isGray16 := srcImg.(*image.Gray16); isGray16 {
		isGray = true
	}
	work := imgToNRGBA(srcImg)

	if cropSquare {
		origW := work.Bounds().Dx()
		origH := work.Bounds().Dy()
		side := origW
		if origH < side {
			side = origH
		}
		left := (origW - side) / 2
		top := (origH - side) / 2
		work = imgCropNRGBA(work, left, top, side, side)
	}

	if width != nil || height != nil {
		origW := work.Bounds().Dx()
		origH := work.Bounds().Dy()
		var targetW, targetH int
		if width != nil && height != nil {
			targetW = *width
			targetH = *height
		} else if width != nil {
			targetW = *width
			targetH = imgPyRound(float64(origH) * float64(*width) / float64(origW))
			if targetH < 1 {
				targetH = 1
			}
		} else {
			targetH = *height
			targetW = imgPyRound(float64(origW) * float64(*height) / float64(origH))
			if targetW < 1 {
				targetW = 1
			}
		}
		work = imgResizeLanczos(work, targetW, targetH)
	}

	if format == "png" {
		var buf bytes.Buffer
		if err := png.Encode(&buf, work); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), "image/png", nil
	}
	if isGray {
		gray := imgNRGBAToGray(work)
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, gray, &jpeg.Options{Quality: 75}); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), "image/jpeg", nil
	}
	// Pillow convert("RGB") drops alpha; flatten to opaque so Go's
	// premultiplying colour conversion keeps the original RGB values.
	for i := 3; i < len(work.Pix); i += 4 {
		work.Pix[i] = 0xff
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, work, &jpeg.Options{Quality: 75}); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), "image/jpeg", nil
}

func imgEtag(payload []byte) string {
	return "\"" + Sha256Hex(payload) + "\""
}

func imgStripWeakPrefix(s string) string {
	if strings.HasPrefix(s, "W/") {
		if len(s) >= 7 {
			return s[7:]
		}
		return ""
	}
	return s
}

func imgEtagMatches(header string, etag string) bool {
	if strings.TrimSpace(header) == "*" {
		return true
	}
	normalized := imgStripWeakPrefix(etag)
	for _, candidate := range strings.Split(header, ",") {
		candidate = strings.TrimSpace(candidate)
		candidate = imgStripWeakPrefix(candidate)
		if candidate == normalized {
			return true
		}
	}
	return false
}

func imgParsePythonInt(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}

// imgParseByteRange mirrors img.py _parse_byte_range exactly: it slices the
// raw header at len("bytes=") (leading spaces included) and, for a
// multi-range spec, honours only the first range.
func imgParseByteRange(header string, total int) (int, int, bool) {
	var spec string
	if len(header) >= 6 {
		spec = header[6:]
	}
	spec = strings.TrimSpace(spec)
	if strings.Contains(spec, ",") {
		spec = strings.TrimSpace(strings.SplitN(spec, ",", 2)[0])
	}
	idx := strings.Index(spec, "-")
	if idx < 0 {
		return 0, 0, false
	}
	startText := strings.TrimSpace(spec[:idx])
	endText := strings.TrimSpace(spec[idx+1:])
	var start, end int
	if startText == "" {
		suffix, ok := imgParsePythonInt(endText)
		if !ok {
			return 0, 0, false
		}
		if suffix <= 0 {
			return 0, 0, false
		}
		start = total - suffix
		if start < 0 {
			start = 0
		}
		end = total - 1
	} else {
		s, ok := imgParsePythonInt(startText)
		if !ok {
			return 0, 0, false
		}
		start = s
		if endText != "" {
			e, ok := imgParsePythonInt(endText)
			if !ok {
				return 0, 0, false
			}
			end = e
		} else {
			end = total - 1
		}
	}
	if start < 0 || end < 0 || start > end || start >= total || total == 0 {
		return 0, 0, false
	}
	if end > total-1 {
		end = total - 1
	}
	return start, end, true
}

// imgLoadSigningKey mirrors _load_signing_key. The bool reports whether
// python's load would have returned a (non-None) key object: for a loaded
// non-RSA key (e.g. EC) the returned private key is nil but loaded is true,
// so signing fails while real-signing range suppression still applies.
func imgLoadSigningKey(value string) (*rsa.PrivateKey, bool) {
	text := strings.TrimSpace(strings.ReplaceAll(value, "\\n", "\n"))
	if strings.Contains(text, "-----BEGIN") {
		block, _ := pem.Decode([]byte(text))
		if block == nil {
			return nil, false
		}
		if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
			return key, true
		}
		if parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
			if rsaKey, ok := parsed.(*rsa.PrivateKey); ok {
				return rsaKey, true
			}
			return nil, true
		}
		if _, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
			return nil, true
		}
		return nil, false
	}
	der, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, false
	}
	if key, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return key, true
	}
	if parsed, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		if rsaKey, ok := parsed.(*rsa.PrivateKey); ok {
			return rsaKey, true
		}
		return nil, true
	}
	if _, err := x509.ParseECPrivateKey(der); err == nil {
		return nil, true
	}
	return nil, false
}

func imgContentSignature(key string, payload []byte, privateKey *rsa.PrivateKey, loaded bool) (string, bool) {
	var encoded string
	if loaded {
		if privateKey == nil {
			return "", false
		}
		hashed := sha1.Sum(payload)
		signature, err := rsa.SignPKCS1v15(rand.Reader, privateKey, crypto.SHA1, hashed[:])
		if err != nil {
			return "", false
		}
		encoded = base64.StdEncoding.EncodeToString(signature)
	} else {
		placeholder := sha1.Sum([]byte("PLACEHOLDER:" + key))
		encoded = base64.StdEncoding.EncodeToString(placeholder[:])
	}
	return "key-id=KEY:RSA:p1.rec.net; data=" + encoded, true
}

// ---------- handlers ----------

func imgGetIndex(c *Ctx) {
	c.OK(Obj{"service": "img", "status": "ok"})
}

func imgAsInt(value any) int {
	return AsInt(value, 0)
}

type imgRandCandidate struct {
	ID   int
	Name string
}

func imgGetRandimg(c *Ctx) {
	var candidates []imgRandCandidate
	for _, row := range IterRecords("images") {
		if imgAsInt(row["Type"]) != 1 || imgAsInt(row["Accessibility"]) == 0 {
			continue
		}
		name, isStr := row["ImageName"].(string)
		if !isStr || !strings.HasPrefix(name, imgSharecameraPrefix) {
			continue
		}
		if _, ok := ReadStatic(name); !ok {
			if _, _, okBlob := ReadBlob("img", name); !okBlob {
				continue
			}
		}
		candidates = append(candidates, imgRandCandidate{ID: imgAsInt(row["Id"]), Name: name})
	}

	if len(candidates) == 0 {
		c.Header("Cache-Control", "no-store")
		c.JSON(404, Obj{"error": "No public ShareCamera images available"})
		return
	}

	idx := 0
	if picked, err := rand.Int(rand.Reader, big.NewInt(int64(len(candidates)))); err == nil && picked != nil {
		idx = int(picked.Int64())
	}
	chosen := candidates[idx]
	payload, contentType := imgResolveImage(chosen.Name)
	c.Header("Cache-Control", "no-store")
	c.Header("X-Image-Id", strconv.Itoa(chosen.ID))
	c.Header("X-Image-Name", chosen.Name)
	c.Data(200, payload, contentType)
}

func imgGetByKey(c *Ctx) {
	key := c.Param("key")
	if strings.Contains(key, "..") || strings.Contains(key, "\\") {
		c.Empty(400)
		return
	}

	var targetWidth *int
	if v, ok := imgParseDimension(c.Query("width")); ok {
		targetWidth = &v
	}
	var targetHeight *int
	if v, ok := imgParseDimension(c.Query("height")); ok {
		targetHeight = &v
	}
	cropSquare := c.Query("cropSquare") == "1"
	payload, contentType := imgResolveImage(key)

	originalPayload, originalContentType := payload, contentType
	transformed := false
	if targetWidth != nil || targetHeight != nil || cropSquare {
		imgTransformMu.Lock()
		newPayload, newContentType, err := imgTransform(payload, targetWidth, targetHeight, cropSquare)
		imgTransformMu.Unlock()
		if err == nil {
			payload, contentType = newPayload, newContentType
			transformed = true
		} else {
			payload, contentType = originalPayload, originalContentType
			transformed = false
		}
	}

	c.Header("Cache-Control", imgCacheControl)

	sig := c.Query("sig")
	var privateKey *rsa.PrivateKey
	loaded := false
	if sig == "p1" && imgEnvFlag("IMG_SIGNING_ENABLED") {
		privateKey, loaded = imgLoadSigningKey(os.Getenv("IMG_SIGNING_KEY"))
	}
	realSigning := loaded

	if sig == "p1" {
		if signature, ok := imgContentSignature(key, payload, privateKey, loaded); ok {
			c.Header("Content-Signature", signature)
		}
	}

	if !transformed {
		etag := imgEtag(payload)
		c.Header("ETag", etag)
		c.Header("Accept-Ranges", "bytes")
		ifNoneMatch := c.R.Header.Get("If-None-Match")
		if ifNoneMatch != "" && imgEtagMatches(ifNoneMatch, etag) {
			c.Empty(304)
			return
		}

		rangeHeader := c.R.Header.Get("Range")
		if rangeHeader != "" && strings.HasPrefix(strings.ToLower(strings.TrimSpace(rangeHeader)), "bytes=") && !realSigning {
			start, end, valid := imgParseByteRange(rangeHeader, len(payload))
			if !valid {
				c.Header("Content-Range", fmt.Sprintf("bytes */%d", len(payload)))
				c.Empty(416)
				return
			}
			c.Header("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
			c.Data(206, payload[start:end+1], contentType)
			return
		}
	}

	c.Data(200, payload, contentType)
}

// imgIdenticonPNG renders a classic GitHub-style identicon for seed:
// MD5(seed) supplies the foreground colour (first three bytes, inverted)
// and the next fifteen hex digits decide the filled cells of a 5x5 grid
// (even digit = filled), mirrored horizontally around the centre column.
func imgIdenticonPNG(seed string, size int) []byte {
	return imgIdenticonPNGSize(seed, size, size)
}

func imgIdenticonPNGSize(seed string, width, height int) []byte {
	hash := md5.Sum([]byte(seed))
	fg := color.NRGBA{R: 255 - hash[0], G: 255 - hash[1], B: 255 - hash[2], A: 255}
	bg := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i] = bg.R
		img.Pix[i+1] = bg.G
		img.Pix[i+2] = bg.B
		img.Pix[i+3] = bg.A
	}
	nibble := func(i int) byte {
		b := hash[i/2]
		if i%2 == 0 {
			return b >> 4
		}
		return b & 0x0f
	}
	for i := 0; i < 15; i++ {
		if nibble(6+i)%2 != 0 {
			continue
		}
		row, col := i/3, i%3
		for _, cc := range []int{col, 4 - col} {
			x0, x1 := cc*width/5, (cc+1)*width/5
			y0, y1 := row*height/5, (row+1)*height/5
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					img.SetNRGBA(x, y, fg)
				}
			}
		}
	}
	return imgPNGEncodeRGBA(img)
}

// imgPNGEncodeRGBA encodes img as a PNG with colour type 6 (RGBA) and
// filter-none scanlines. Go's png encoder downgrades fully-opaque images
// to colour type 2 (RGB); the client's Photon image loader rejects those
// (identicons rendered as the fallback image while RGBA avatar PNGs and
// JPEGs load fine), so emit RGBA explicitly.
func imgPNGEncodeRGBA(img *image.NRGBA) []byte {
	var buf bytes.Buffer
	buf.WriteString("\x89PNG\r\n\x1a\n")
	writeChunk := func(typ string, data []byte) {
		var lenBuf [4]byte
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(data)))
		buf.Write(lenBuf[:])
		buf.WriteString(typ)
		buf.Write(data)
		crc := crc32.NewIEEE()
		crc.Write([]byte(typ))
		crc.Write(data)
		var crcBuf [4]byte
		binary.BigEndian.PutUint32(crcBuf[:], crc.Sum32())
		buf.Write(crcBuf[:])
	}
	bounds := img.Bounds()
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(bounds.Dx()))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(bounds.Dy()))
	ihdr[8] = 8 // bit depth
	ihdr[9] = 6 // colour type RGBA
	writeChunk("IHDR", ihdr)
	var raw bytes.Buffer
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		raw.WriteByte(0)
		off := img.PixOffset(bounds.Min.X, y)
		raw.Write(img.Pix[off : off+bounds.Dx()*4])
	}
	var comp bytes.Buffer
	zw := zlib.NewWriter(&comp)
	_, _ = zw.Write(raw.Bytes())
	_ = zw.Close()
	writeChunk("IDAT", comp.Bytes())
	writeChunk("IEND", nil)
	return buf.Bytes()
}

func imgGetIdenticon(c *Ctx) {
	raw := c.Param("seed")
	if strings.Contains(raw, "..") || strings.Contains(raw, "\\") {
		c.Empty(400)
		return
	}
	if !strings.HasSuffix(raw, ".png") {
		c.Empty(404)
		return
	}
	seed := strings.TrimSuffix(raw, ".png")
	if seed == "" {
		c.Empty(404)
		return
	}
	// Clients request profile images at an exact size (?width=512):
	// honour width/height like the img service's transform does, with
	// ?size= as a square shorthand. Invalid values fall back to 420.
	width, height := 420, 420
	if q := c.Query("size"); q != "" {
		if n, ok := imgParsePythonInt(q); ok && n >= 5 && n <= 2048 {
			width, height = n, n
		}
	}
	if q := c.Query("width"); q != "" {
		if n, ok := imgParsePythonInt(q); ok && n >= 5 && n <= 2048 {
			width = n
			if c.Query("height") == "" {
				height = n
			}
		}
	}
	if q := c.Query("height"); q != "" {
		if n, ok := imgParsePythonInt(q); ok && n >= 5 && n <= 2048 {
			height = n
			if c.Query("width") == "" && c.Query("size") == "" {
				width = n
			}
		}
	}
	ua := c.R.Header.Get("User-Agent")
	if len(ua) > 80 {
		ua = ua[:80]
	}
	fmt.Printf("[identicon] %s seed=%q %dx%d sig=%q if-none-match=%q accept=%q ua=%q\n",
		c.R.Method, seed, width, height, c.Query("sig"), c.R.Header.Get("If-None-Match"), c.R.Header.Get("Accept"), ua)
	payload := imgIdenticonPNGSize(seed, width, height)
	c.Header("Cache-Control", imgCacheControl)
	// Mirror imgGetByKey: clients fetching profile/avatar images with
	// ?sig=p1 expect a Content-Signature header (placeholder when no
	// signing key is configured) and refuse to render without one.
	if c.Query("sig") == "p1" {
		var privateKey *rsa.PrivateKey
		loaded := false
		if imgEnvFlag("IMG_SIGNING_ENABLED") {
			privateKey, loaded = imgLoadSigningKey(os.Getenv("IMG_SIGNING_KEY"))
		}
		sigKey := strings.TrimPrefix(c.R.URL.Path, "/img/")
		if signature, ok := imgContentSignature(sigKey, payload, privateKey, loaded); ok {
			c.Header("Content-Signature", signature)
		}
	}
	etag := imgEtag(payload)
	c.Header("ETag", etag)
	if ifNoneMatch := c.R.Header.Get("If-None-Match"); ifNoneMatch != "" && imgEtagMatches(ifNoneMatch, etag) {
		c.Empty(304)
		return
	}
	// Explicit length: avoids chunked encoding, which some client image
	// loaders sit waiting on until connection close.
	c.Header("Content-Length", strconv.Itoa(len(payload)))
	c.Data(200, payload, "image/png")
}

func registerImg(r *Router) {
	r.Get("/", imgGetIndex)
	r.Get("/randimg", imgGetRandimg)
	r.Get("/identicon/{seed:path}", imgGetIdenticon)
	r.Get("/identicon2/{seed:path}", imgGetIdenticon)
	r.Get("/{key:path}", imgGetByKey)
}
