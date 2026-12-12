package core

import (
	"bytes"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-zoox/ingress/core/compression"
	"github.com/go-zoox/zoox"
)

// compressionProfileForMatch resolves the merged compression profile for a
// matched route/path. A nil result means the feature is not compiled (admin
// runtime without a full prepare) and is treated as disabled.
func (c *core) compressionProfileForMatch(ruleIdx, pathIdx int) *compression.Profile {
	if c == nil || c.compression == nil {
		return nil
	}
	return c.compression.For(ruleIdx, pathIdx)
}

// compressionCodingForProxy returns the negotiated coding for a proxied static
// asset request ("" when the request is not eligible).
func (c *core) compressionCodingForProxy(ctx *zoox.Context, ruleIdx, pathIdx int) compression.Coding {
	profile := c.compressionProfileForMatch(ruleIdx, pathIdx)
	if profile == nil || !profile.Enabled() || ctx.Request.Method != http.MethodGet {
		return compression.Identity
	}
	if !profile.StaticRequest(ctx.Path) {
		return compression.Identity
	}
	if ctx.Request.Header.Get("Range") != "" {
		return compression.Identity
	}
	coding := profile.Negotiate(ctx.Request.Header.Get("Accept-Encoding"))
	if coding == compression.Identity {
		return compression.Identity
	}
	return coding
}

// compressionCodingForFileServer returns the negotiated coding for a
// file_server request. The caller must still check Content-Type and size after
// reading the file (see Profile.ResponseCompressible).
func (c *core) compressionCodingForFileServer(ctx *zoox.Context, ruleIdx, pathIdx int, fileExt string) compression.Coding {
	profile := c.compressionProfileForMatch(ruleIdx, pathIdx)
	if profile == nil || !profile.Enabled() || ctx.Request.Method != http.MethodGet {
		return compression.Identity
	}
	if !profile.StaticFile(ctx.Path, fileExt) {
		return compression.Identity
	}
	if ctx.Request.Header.Get("Range") != "" {
		return compression.Identity
	}
	coding := profile.Negotiate(ctx.Request.Header.Get("Accept-Encoding"))
	if coding == compression.Identity {
		return compression.Identity
	}
	return coding
}

// compressionCodingForHandlerCache returns the negotiated coding for a handler
// cache hit. Non-file_server handlers only compress static request paths;
// file_server entries are additionally gated by the stored Content-Type/size.
func (c *core) compressionCodingForHandlerCache(ctx *zoox.Context, ruleIdx, pathIdx int, handlerType string) compression.Coding {
	profile := c.compressionProfileForMatch(ruleIdx, pathIdx)
	if profile == nil || !profile.Enabled() || ctx.Request.Method != http.MethodGet {
		return compression.Identity
	}
	if !profile.StaticRequest(ctx.Path) && handlerType != handlerTypeFileServer {
		return compression.Identity
	}
	if ctx.Request.Header.Get("Range") != "" {
		return compression.Identity
	}
	coding := profile.Negotiate(ctx.Request.Header.Get("Accept-Encoding"))
	if coding == compression.Identity {
		return compression.Identity
	}
	return coding
}

// applyCompressionHeaders rewrites headers for an encoded response body.
// length < 0 means the length is unknown (streaming / chunked).
func applyCompressionHeaders(header http.Header, coding compression.Coding, length int64) {
	header.Del("Content-Length")
	if length >= 0 {
		header.Set("Content-Length", strconv.FormatInt(length, 10))
	}
	header.Set("Content-Encoding", string(coding))
	header.Del("Content-Range")
	header.Del("Accept-Ranges")
	header.Del("Content-MD5")
	weakenETagHeader(header)
	addVaryAcceptEncoding(header)
}

func addVaryAcceptEncoding(header http.Header) {
	for _, value := range header.Values("Vary") {
		for _, token := range strings.Split(value, ",") {
			token = strings.TrimSpace(token)
			if token == "*" || strings.EqualFold(token, "Accept-Encoding") {
				return
			}
		}
	}
	header.Add("Vary", "Accept-Encoding")
}

func weakenETagHeader(header http.Header) {
	etag := strings.TrimSpace(header.Get("ETag"))
	if etag == "" || strings.HasPrefix(etag, "W/") {
		return
	}
	if strings.HasPrefix(etag, `"`) || strings.HasPrefix(etag, `'`) {
		header.Set("ETag", "W/"+etag)
		return
	}
	header.Set("ETag", `W/"`+etag+`"`)
}

// compressionCodingForProxyResponse decides which coding (if any) to apply to a
// proxy response whose request passed the static-asset gate.
func (c *core) compressionCodingForProxyResponse(ctx *zoox.Context, profile *compression.Profile, res *http.Response) compression.Coding {
	if profile == nil || !profile.Enabled() || ctx.Request.Method != http.MethodGet {
		return compression.Identity
	}
	if !profile.ResponseCompressible(res.StatusCode, res.Header) {
		return compression.Identity
	}
	coding := profile.Negotiate(ctx.Request.Header.Get("Accept-Encoding"))
	if coding == compression.Identity {
		return compression.Identity
	}
	return coding
}

// compressProxyResponse compresses res in place. Small known bodies are
// buffered so Content-Length can be preserved; larger/unknown bodies are
// streamed through compression.NewReadCloser.
func compressProxyResponse(res *http.Response, profile *compression.Profile, coding compression.Coding) error {
	if res == nil || res.Body == nil {
		return nil
	}
	level := profile.Level(coding)
	if res.ContentLength >= 0 && res.ContentLength <= compression.SmallBodyLimit {
		body, err := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if err != nil {
			return err
		}
		encoded, err := compression.CompressBuffer(coding, level, body)
		if err != nil {
			return err
		}
		applyCompressionHeaders(res.Header, coding, int64(len(encoded)))
		res.Body = io.NopCloser(bytes.NewReader(encoded))
		res.ContentLength = int64(len(encoded))
		return nil
	}

	stream, err := compression.NewReadCloser(coding, level, res.Body)
	if err != nil {
		return err
	}
	applyCompressionHeaders(res.Header, coding, -1)
	res.Body = stream
	res.ContentLength = -1
	return nil
}

// serveHTTPCacheHitCompressed replays a cached handler/service entry while
// honoring the negotiated coding.
//
//   - identity entries are compressed on the fly when coding != Identity and the
//     stored status/type/size allow it (backend.cache always stores identity);
//   - already-encoded entries are only served when the client accepts that
//     coding, otherwise the caller falls back to the origin.
//
// It returns whether the hit was served, the coding applied, the status code and
// the body length written.
func serveHTTPCacheHitCompressed(ctx *zoox.Context, pc *httpCacheRuntime, cacheKey string, profile *compression.Profile, coding compression.Coding) (bool, compression.Coding, int, int64) {
	if !httpCacheMethodAllowed(ctx.Method, pc) {
		return false, compression.Identity, 0, 0
	}
	if httpCacheRequestBypasses(ctx.Request, pc) {
		return false, compression.Identity, 0, 0
	}

	var entry httpCacheEntry
	if err := ctx.Cache().Get(cacheKey, &entry); err != nil {
		return false, compression.Identity, 0, 0
	}

	storedCoding, _ := compression.StoredCoding(http.Header(entry.Header))
	if storedCoding != compression.Identity {
		// Cached upstream-compressed body: never transcode in v1.
		if profile == nil || !profile.ClientAccepts(ctx.Request.Header.Get("Accept-Encoding"), storedCoding) {
			return false, compression.Identity, 0, 0
		}
		writeHTTPCacheHit(ctx, &entry, pc)
		return true, storedCoding, entry.StatusCode, int64(len(entry.Body))
	}

	h := http.Header(entry.Header)
	if coding == compression.Identity || profile == nil || !profile.ResponseCompressible(entry.StatusCode, h) || !profile.SizeEligible(int64(len(entry.Body))) {
		writeHTTPCacheHit(ctx, &entry, pc)
		return true, compression.Identity, entry.StatusCode, int64(len(entry.Body))
	}

	encoded, err := compression.CompressBuffer(coding, profile.Level(coding), entry.Body)
	if err != nil {
		writeHTTPCacheHit(ctx, &entry, pc)
		return true, compression.Identity, entry.StatusCode, int64(len(entry.Body))
	}

	dst := ctx.Writer.Header()
	for k, vs := range h {
		for _, v := range vs {
			dst.Add(k, v)
		}
	}
	if pc != nil && pc.SkipVary {
		dst.Del(headerVary)
	}
	applyBackendCacheHitHeader(dst, pc)
	applyCompressionHeaders(dst, coding, int64(len(encoded)))

	if ctx.Method == http.MethodHead {
		ctx.Status(entry.StatusCode)
		return true, coding, entry.StatusCode, int64(len(encoded))
	}
	ctx.Status(entry.StatusCode)
	if len(encoded) > 0 {
		_, _ = ctx.Writer.Write(encoded)
	}
	return true, coding, entry.StatusCode, int64(len(encoded))
}

// compressionLogValue formats a negotiated coding for the access log.
func compressionLogValue(coding compression.Coding) string {
	if coding == "" || coding == compression.Identity {
		return ""
	}
	return string(coding)
}

// compressionLogValueForPolicy is compressionLogValue plus the "off" marker: a
// request that matches the static-asset compression policy but is served
// uncompressed logs compress=off, so operators can tell "not applicable" apart
// from "compressed" and "upstream already compressed".
func compressionLogValueForPolicy(profile *compression.Profile, method, requestPath, applied string) string {
	if applied != "" {
		return applied
	}
	if profile == nil || !profile.Enabled() || method != http.MethodGet {
		return ""
	}
	if !profile.StaticRequest(requestPath) {
		return ""
	}
	return "off"
}
