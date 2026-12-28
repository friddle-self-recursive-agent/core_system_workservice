package sessionchat

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	attachmentTextPerFile = 32 << 10
	attachmentTextTotal   = 64 << 10
)

// attachmentText extracts readable text for a model from a stored attachment.
// Text files are returned as-is; Office Open XML containers and simple PDF
// streams are decoded without external tools. Unknown binary formats return ok=false.
func attachmentText(path string, file Attachment, budget int) (string, bool) {
	if budget <= 0 {
		return "", false
	}
	switch {
	case strings.EqualFold(filepath.Ext(file.Name), ".zip"):
		return archiveBrief(path, budget)
	case textAttachment(file):
		return readTextAttachment(path, budget)
	case officeDocument(file):
		if text, ok := readOfficeText(path, budget); ok && strings.TrimSpace(text) != "" {
			return trimToRunes(text, budget), true
		}
	case strings.EqualFold(filepath.Ext(file.Name), ".pdf") || file.MIME == "application/pdf":
		if text, ok := readPDFText(path, budget); ok && strings.TrimSpace(text) != "" {
			return trimToRunes(text, budget), true
		}
	}
	return "", false
}

func textAttachment(file Attachment) bool {
	if file.Preview == "text" {
		return true
	}
	media := strings.ToLower(strings.TrimSpace(strings.Split(file.MIME, ";")[0]))
	if strings.HasPrefix(media, "text/") {
		return true
	}
	switch media {
	case "application/json", "application/xml", "application/yaml", "application/x-yaml", "application/javascript", "application/x-javascript":
		return true
	}
	return false
}

func readTextAttachment(path string, budget int) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, int64(budget*4+4)))
	if err != nil || len(raw) == 0 {
		return "", false
	}
	if utf8.Valid(raw) {
		return trimToRunes(string(raw), budget), true
	}
	// Some legacy text files are GB18030/GBK; a best-effort UTF-8 conversion
	// is unavailable in stdlib, so report failure instead of mojibake.
	return "", false
}

// readOfficeText extracts paragraphs and shared strings from OOXML packages.
func readOfficeText(path string, budget int) (string, bool) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return "", false
	}
	defer zr.Close()
	var parts []string
	for _, f := range zr.File {
		name := strings.ToLower(f.Name)
		if !(strings.HasPrefix(name, "word/") && strings.HasSuffix(name, ".xml") ||
			strings.HasPrefix(name, "xl/") && strings.HasSuffix(name, ".xml") ||
			strings.HasPrefix(name, "ppt/") && strings.HasSuffix(name, ".xml")) {
			continue
		}
		if strings.Contains(name, "theme") || strings.Contains(name, "styles") || strings.Contains(name, "settings") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(rc, 4<<20))
		_ = rc.Close()
		if readErr != nil || len(data) == 0 {
			continue
		}
		text := xmlText(data)
		if strings.TrimSpace(text) != "" {
			parts = append(parts, text)
		}
		if len(strings.Join(parts, "\n")) > budget*4 {
			break
		}
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, "\n"), true
}

// xmlText returns character data from XML, adding line breaks at paragraph
// and table cell boundaries so tabular documents stay readable.
func xmlText(data []byte) string {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var b strings.Builder
	var lastSpace bool
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.CharData:
			s := string(t)
			s = strings.Join(strings.Fields(s), " ")
			if s == "" {
				continue
			}
			if b.Len() > 0 && !lastSpace {
				b.WriteByte(' ')
			}
			b.WriteString(s)
			lastSpace = false
		case xml.EndElement:
			loc := strings.ToLower(t.Name.Local)
			if loc == "p" || loc == "tr" || loc == "li" || loc == "row" || loc == "br" {
				b.WriteByte('\n')
				lastSpace = true
			} else if loc == "tc" || loc == "c" {
				b.WriteByte(' ')
				lastSpace = true
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// readPDFText performs a bounded scan of PDF content streams. It handles
// FlateDecode streams and the common text-showing operators; scanned or
// encrypted PDFs without text operators return ok=false.
func readPDFText(path string, budget int) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 8<<20))
	if err != nil || !bytes.HasPrefix(raw, []byte("%PDF-")) {
		return "", false
	}
	var out strings.Builder
	for pos := 0; pos < len(raw) && out.Len() < budget*4; {
		idx := bytes.Index(raw[pos:], []byte("stream"))
		if idx < 0 {
			break
		}
		start := pos + idx + len("stream")
		if start < len(raw) && raw[start] == '\r' {
			start++
		}
		if start < len(raw) && raw[start] == '\n' {
			start++
		}
		end := bytes.Index(raw[start:], []byte("endstream"))
		if end < 0 {
			break
		}
		stream := raw[start : start+end]
		dictStart := bytes.LastIndex(raw[:pos+idx], []byte("<<"))
		if dictStart >= 0 && dictStart < pos+idx {
			dict := raw[dictStart : pos+idx]
			if bytes.Contains(dict, []byte("/FlateDecode")) {
				if zr, zerr := zlib.NewReader(bytes.NewReader(stream)); zerr == nil {
					if inflated, rerr := io.ReadAll(io.LimitReader(zr, 4<<20)); rerr == nil {
						stream = inflated
					}
					_ = zr.Close()
				}
			}
		}
		out.WriteString(pdfContentText(stream))
		out.WriteByte('\n')
		pos = start + end + len("endstream")
	}
	text := strings.TrimSpace(out.String())
	if text == "" {
		return "", false
	}
	return text, true
}

var (
	pdfLiteral   = regexp.MustCompile(`\((?:\\.|[^\\)])*\)`)
	pdfHexString = regexp.MustCompile(`<([0-9A-Fa-f\s]+)>`)
)

// pdfContentText extracts literal and hex strings from text operators.
func pdfContentText(stream []byte) string {
	if !bytes.Contains(stream, []byte("Tj")) && !bytes.Contains(stream, []byte("TJ")) &&
		!bytes.Contains(stream, []byte("Td")) && !bytes.Contains(stream, []byte("'")) {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(stream); i++ {
		if stream[i] == '(' {
			// Read a balanced literal string.
			depth := 1
			var lit bytes.Buffer
			j := i + 1
			for ; j < len(stream) && depth > 0; j++ {
				c := stream[j]
				if c == '\\' && j+1 < len(stream) {
					j++
					switch stream[j] {
					case 'n':
						lit.WriteByte('\n')
					case 'r':
						lit.WriteByte('\r')
					case 't':
						lit.WriteByte('\t')
					case 'b':
						lit.WriteByte('\b')
					case 'f':
						lit.WriteByte('\f')
					case '\n':
					case '\r':
						if j+1 < len(stream) && stream[j+1] == '\n' {
							j++
						}
					default:
						lit.WriteByte(stream[j])
					}
					continue
				}
				if c == '(' {
					depth++
				} else if c == ')' {
					depth--
					if depth == 0 {
						break
					}
				}
				lit.WriteByte(c)
			}
			if depth == 0 {
				if s := decodePDFTextBytes(lit.Bytes()); strings.TrimSpace(s) != "" {
					if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
						b.WriteByte(' ')
					}
					b.WriteString(s)
				}
				i = j
			}
		} else if stream[i] == '<' && i+1 < len(stream) && stream[i+1] != '<' {
			end := bytes.IndexByte(stream[i+1:], '>')
			if end >= 0 {
				raw := stream[i+1 : i+1+end]
				if allHexOrSpace(raw) {
					if s := decodePdfHex(raw); strings.TrimSpace(s) != "" {
						if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
							b.WriteByte(' ')
						}
						b.WriteString(s)
					}
					i = i + 1 + end
				}
			}
		}
		if len(b.String()) > attachmentTextTotal*4 {
			break
		}
	}
	text := b.String()
	// Rejoin words split by Td/TJ as spaces; line feed hints keep paragraphs.
	lines := strings.Fields(text)
	return strings.Join(lines, " ")
}

func allHexOrSpace(raw []byte) bool {
	has := false
	for _, c := range raw {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
			has = true
		case c == ' ', c == '\n', c == '\r', c == '\t':
		default:
			return false
		}
	}
	return has
}

func decodePdfHex(raw []byte) string {
	digits := make([]byte, 0, len(raw))
	for _, c := range raw {
		if c != ' ' && c != '\n' && c != '\r' && c != '\t' {
			digits = append(digits, c)
		}
	}
	if len(digits)%2 != 0 {
		digits = append(digits, '0')
	}
	out := make([]byte, 0, len(digits)/2)
	for i := 0; i < len(digits); i += 2 {
		v, err := strconv.ParseUint(string(digits[i:i+2]), 16, 8)
		if err != nil {
			return ""
		}
		out = append(out, byte(v))
	}
	return decodePDFTextBytes(out)
}

func decodePDFTextBytes(raw []byte) string {
	if len(raw) >= 2 && raw[0] == 0xFE && raw[1] == 0xFF {
		// UTF-16BE text string.
		var r []rune
		for i := 2; i+1 < len(raw); i += 2 {
			r = append(r, rune(raw[i])<<8|rune(raw[i+1]))
		}
		return string(r)
	}
	if utf8.Valid(raw) {
		return string(raw)
	}
	return string(bytes.ToValidUTF8(raw, []byte("?")))
}

func trimToRunes(s string, budget int) string {
	r := []rune(s)
	if len(r) <= budget {
		return s
	}
	return string(r[:budget]) + fmt.Sprintf("\n…（已截断，原文约 %d 字符）", len(r))
}
