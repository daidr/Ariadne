package runner

import (
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// An unfinished string can be displayed but must never be used as an ID or edit anchor.
type growingString string

func previewString(value any) string {
	switch value := value.(type) {
	case string:
		return value
	case growingString:
		return string(value)
	default:
		return ""
	}
}

func prefixEOF(err error) bool { return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) }

func prefixObject(source string) args {
	var parser jsonPrefixParser
	return parser.Update(source)
}

const (
	maxPrefixDepth  = 24
	maxPrefixNumLen = 1024
	boundaryWindow  = 64
)

type prefixContainerKind uint8

const (
	prefixObjectContainer prefixContainerKind = iota
	prefixArrayContainer
)

type prefixExpect uint8

const (
	expectKeyOrEnd prefixExpect = iota
	expectKey
	expectColon
	expectValue
	expectValueOrEnd
	expectCommaOrEnd
)

type prefixStrState uint8

const (
	strNormal prefixStrState = iota
	strEscape
	strUnicode
	strUTF8
)

type prefixNumState uint8

const (
	numAfterMinus prefixNumState = iota
	numZero
	numInt
	numDot
	numFrac
	numExp
	numExpSign
	numExpDigits
)

type prefixFrame struct {
	kind        prefixContainerKind
	obj         args
	arr         []any
	expect      prefixExpect
	key         string
	parentKey   string
	parentIndex int
	valueActive bool
}

// jsonPrefixParser incrementally parses a growing JSON object prefix in O(N) total time.
// Completed strings are stored as string; the currently open string is stored as growingString.
type jsonPrefixParser struct {
	root   args
	frames []prefixFrame
	done   bool
	failed bool

	// Active string state.
	inString      bool
	stringIsKey   bool
	strState      prefixStrState
	strBuilder    strings.Builder
	highSurrogate rune
	hexBuf        [4]byte
	hexLen        int
	utf8Buf       [4]byte
	utf8Len       int

	// Active literal (true/false/null) state.
	inLiteral bool
	litTarget string
	litPos    int

	// Active number state.
	inNumber bool
	numState prefixNumState
	numBuf   []byte

	// O(1) prefix-continuation fingerprint for Update().
	totalLen int
	head     [boundaryWindow]byte
	headLen  int
	tail     [boundaryWindow]byte
	tailLen  int
}

// Reset discards all incremental parser state.
func (p *jsonPrefixParser) Reset() {
	*p = jsonPrefixParser{}
}

// Update advances the parser with the latest cumulative JSON prefix.
// When source continues the previously parsed prefix, only the newly appended bytes are scanned.
func (p *jsonPrefixParser) Update(source string) args {
	if p.totalLen == len(source) && p.matchesBoundary(source) {
		return p.Result()
	}
	if len(source) > p.totalLen && p.matchesBoundary(source) {
		delta := source[p.totalLen:]
		p.append(delta)
		p.recordBoundary(source)
		return p.Result()
	}
	p.Reset()
	p.append(source)
	p.recordBoundary(source)
	return p.Result()
}

// Result returns the parsed root object prefix, or nil if invalid or not yet started.
func (p *jsonPrefixParser) Result() args {
	if p.failed || p.root == nil {
		return nil
	}
	return p.root
}

func (p *jsonPrefixParser) matchesBoundary(source string) bool {
	if p.totalLen == 0 {
		return true
	}
	if len(source) < p.totalLen {
		return false
	}
	for i := 0; i < p.headLen; i++ {
		if source[i] != p.head[i] {
			return false
		}
	}
	tailStart := p.totalLen - p.tailLen
	for i := 0; i < p.tailLen; i++ {
		if source[tailStart+i] != p.tail[i] {
			return false
		}
	}
	return true
}

func (p *jsonPrefixParser) recordBoundary(source string) {
	if p.headLen < boundaryWindow {
		p.headLen = copy(p.head[:], source)
	}
	if len(source) <= boundaryWindow {
		p.tailLen = copy(p.tail[:], source)
	} else {
		p.tailLen = copy(p.tail[:], source[len(source)-boundaryWindow:])
	}
	p.totalLen = len(source)
}

func (p *jsonPrefixParser) append(delta string) {
	if p.failed || p.done || len(delta) == 0 {
		return
	}
	i := 0
	for i < len(delta) && !p.failed && !p.done {
		switch {
		case p.inString:
			i = p.consumeString(delta, i)
		case p.inLiteral:
			i = p.consumeLiteral(delta, i)
		case p.inNumber:
			i = p.consumeNumber(delta, i)
		default:
			i = p.consumeStructural(delta, i)
		}
	}
	if !p.failed && p.inString && !p.stringIsKey {
		p.syncGrowingString()
	}
}

func isJSONSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

func (p *jsonPrefixParser) consumeStructural(delta string, i int) int {
	for i < len(delta) && isJSONSpace(delta[i]) {
		i++
	}
	if i >= len(delta) {
		return i
	}
	b := delta[i]
	if len(p.frames) == 0 {
		if b != '{' {
			p.failed = true
			return len(delta)
		}
		p.root = args{}
		p.frames = append(p.frames, prefixFrame{
			kind:   prefixObjectContainer,
			obj:    p.root,
			expect: expectKeyOrEnd,
		})
		return i + 1
	}

	frame := &p.frames[len(p.frames)-1]
	switch frame.expect {
	case expectKeyOrEnd:
		if b == '}' {
			p.popFrame()
			return i + 1
		}
		if b == '"' {
			p.startString(true)
			return i + 1
		}
		p.failed = true
		return len(delta)

	case expectKey:
		if b == '"' {
			p.startString(true)
			return i + 1
		}
		p.failed = true
		return len(delta)

	case expectColon:
		if b == ':' {
			frame.expect = expectValue
			return i + 1
		}
		p.failed = true
		return len(delta)

	case expectCommaOrEnd:
		if frame.kind == prefixObjectContainer {
			if b == '}' {
				p.popFrame()
				return i + 1
			}
			if b == ',' {
				frame.expect = expectKey
				return i + 1
			}
		} else {
			if b == ']' {
				p.popFrame()
				return i + 1
			}
			if b == ',' {
				frame.expect = expectValue
				return i + 1
			}
		}
		p.failed = true
		return len(delta)

	case expectValueOrEnd, expectValue:
		if len(p.frames) > maxPrefixDepth {
			p.failed = true
			return len(delta)
		}
		if frame.expect == expectValueOrEnd && b == ']' {
			p.popFrame()
			return i + 1
		}
		switch b {
		case '{':
			child := args{}
			p.attachValue(child, false)
			p.frames = append(p.frames, prefixFrame{
				kind:   prefixObjectContainer,
				obj:    child,
				expect: expectKeyOrEnd,
			})
			return i + 1
		case '[':
			child := []any{}
			parentKey, parentIndex := p.attachArray(child)
			p.frames = append(p.frames, prefixFrame{
				kind:        prefixArrayContainer,
				arr:         child,
				expect:      expectValueOrEnd,
				parentKey:   parentKey,
				parentIndex: parentIndex,
			})
			return i + 1
		case '"':
			p.startString(false)
			p.attachValue(growingString(""), true)
			return i + 1
		case 't':
			p.inLiteral, p.litTarget, p.litPos = true, "true", 1
			return i + 1
		case 'f':
			p.inLiteral, p.litTarget, p.litPos = true, "false", 1
			return i + 1
		case 'n':
			p.inLiteral, p.litTarget, p.litPos = true, "null", 1
			return i + 1
		case '-':
			p.startNumber(b, numAfterMinus)
			return i + 1
		case '0':
			p.startNumber(b, numZero)
			return i + 1
		default:
			if b >= '1' && b <= '9' {
				p.startNumber(b, numInt)
				return i + 1
			}
			p.failed = true
			return len(delta)
		}
	}

	p.failed = true
	return len(delta)
}

func (p *jsonPrefixParser) popFrame() {
	p.frames = p.frames[:len(p.frames)-1]
	if len(p.frames) == 0 {
		p.done = true
		return
	}
	p.frames[len(p.frames)-1].expect = expectCommaOrEnd
}

func (p *jsonPrefixParser) attachValue(value any, active bool) {
	idx := len(p.frames) - 1
	frame := &p.frames[idx]
	if frame.kind == prefixObjectContainer {
		frame.obj[frame.key] = value
		frame.valueActive = active
		return
	}
	frame.arr = append(frame.arr, value)
	frame.valueActive = active
	p.syncArrayToParent(idx)
}

func (p *jsonPrefixParser) attachArray(child []any) (string, int) {
	idx := len(p.frames) - 1
	frame := &p.frames[idx]
	if frame.kind == prefixObjectContainer {
		frame.obj[frame.key] = child
		return frame.key, -1
	}
	frame.arr = append(frame.arr, child)
	p.syncArrayToParent(idx)
	return "", len(frame.arr) - 1
}

func (p *jsonPrefixParser) syncArrayToParent(idx int) {
	if idx == 0 {
		return
	}
	parent := &p.frames[idx-1]
	child := &p.frames[idx]
	if parent.kind == prefixObjectContainer {
		parent.obj[child.parentKey] = child.arr
	} else {
		parent.arr[child.parentIndex] = child.arr
	}
}

func (p *jsonPrefixParser) syncGrowingString() {
	if len(p.frames) == 0 {
		return
	}
	frame := &p.frames[len(p.frames)-1]
	val := growingString(p.strBuilder.String())
	if frame.kind == prefixObjectContainer {
		frame.obj[frame.key] = val
	} else if frame.valueActive && len(frame.arr) > 0 {
		frame.arr[len(frame.arr)-1] = val
	}
}

func (p *jsonPrefixParser) startString(isKey bool) {
	p.inString = true
	p.stringIsKey = isKey
	p.strState = strNormal
	p.strBuilder = strings.Builder{}
	p.highSurrogate = 0
	p.hexLen = 0
	p.utf8Len = 0
}

func (p *jsonPrefixParser) finishString() {
	if p.utf8Len > 0 {
		p.flushInvalidUTF8()
	}
	if p.highSurrogate != 0 {
		p.strBuilder.WriteRune(utf8.RuneError)
		p.highSurrogate = 0
	}
	value := p.strBuilder.String()
	p.inString = false
	p.strState = strNormal
	p.strBuilder = strings.Builder{}

	frame := &p.frames[len(p.frames)-1]
	if p.stringIsKey {
		frame.key = value
		frame.expect = expectColon
		return
	}
	if frame.kind == prefixObjectContainer {
		frame.obj[frame.key] = value
	} else if frame.valueActive && len(frame.arr) > 0 {
		frame.arr[len(frame.arr)-1] = value
	}
	frame.valueActive = false
	frame.expect = expectCommaOrEnd
}

func (p *jsonPrefixParser) flushInvalidUTF8() {
	for k := 0; k < p.utf8Len; {
		r, size := utf8.DecodeRune(p.utf8Buf[k:p.utf8Len])
		p.strBuilder.WriteRune(r)
		k += size
	}
	p.utf8Len = 0
}

func (p *jsonPrefixParser) consumeString(delta string, i int) int {
	for i < len(delta) {
		switch p.strState {
		case strNormal:
			b := delta[i]
			if b == '\\' {
				p.strState = strEscape
				i++
				continue
			}
			if p.highSurrogate != 0 {
				p.strBuilder.WriteRune(utf8.RuneError)
				p.highSurrogate = 0
			}
			if b == '"' {
				p.finishString()
				return i + 1
			}
			if b < 0x20 {
				p.failed = true
				return len(delta)
			}
			if b < utf8.RuneSelf {
				start := i
				i++
				for i < len(delta) {
					c := delta[i]
					if c < 0x20 || c >= utf8.RuneSelf || c == '"' || c == '\\' {
						break
					}
					i++
				}
				p.strBuilder.WriteString(delta[start:i])
				continue
			}
			if !utf8.FullRuneInString(delta[i:]) {
				p.utf8Len = copy(p.utf8Buf[:], delta[i:])
				p.strState = strUTF8
				return len(delta)
			}
			r, size := utf8.DecodeRuneInString(delta[i:])
			if r == utf8.RuneError && size == 1 {
				p.strBuilder.WriteRune(utf8.RuneError)
				i++
			} else {
				start := i
				i += size
				for i < len(delta) {
					c := delta[i]
					if c < 0x20 || c == '"' || c == '\\' {
						break
					}
					if c < utf8.RuneSelf {
						i++
						continue
					}
					if !utf8.FullRuneInString(delta[i:]) {
						break
					}
					nr, nsize := utf8.DecodeRuneInString(delta[i:])
					if nr == utf8.RuneError && nsize == 1 {
						break
					}
					i += nsize
				}
				p.strBuilder.WriteString(delta[start:i])
			}

		case strUTF8:
			b := delta[i]
			if b&0xC0 != 0x80 {
				p.flushInvalidUTF8()
				p.strState = strNormal
				continue
			}
			p.utf8Buf[p.utf8Len] = b
			p.utf8Len++
			i++
			if utf8.FullRune(p.utf8Buf[:p.utf8Len]) {
				r, size := utf8.DecodeRune(p.utf8Buf[:p.utf8Len])
				p.strBuilder.WriteRune(r)
				if size < p.utf8Len {
					rest := p.utf8Len - size
					copy(p.utf8Buf[:rest], p.utf8Buf[size:p.utf8Len])
					p.utf8Len = rest
					p.flushInvalidUTF8()
				} else {
					p.utf8Len = 0
				}
				p.strState = strNormal
			}

		case strEscape:
			b := delta[i]
			i++
			if b == 'u' {
				p.strState = strUnicode
				p.hexLen = 0
				continue
			}
			if p.highSurrogate != 0 {
				p.strBuilder.WriteRune(utf8.RuneError)
				p.highSurrogate = 0
			}
			switch b {
			case '"', '\\', '/':
				p.strBuilder.WriteByte(b)
			case 'b':
				p.strBuilder.WriteByte('\b')
			case 'f':
				p.strBuilder.WriteByte('\f')
			case 'n':
				p.strBuilder.WriteByte('\n')
			case 'r':
				p.strBuilder.WriteByte('\r')
			case 't':
				p.strBuilder.WriteByte('\t')
			default:
				p.failed = true
				return len(delta)
			}
			p.strState = strNormal

		case strUnicode:
			b := delta[i]
			if !isHexDigit(b) {
				p.failed = true
				return len(delta)
			}
			p.hexBuf[p.hexLen] = b
			p.hexLen++
			i++
			if p.hexLen == 4 {
				u := parseHex4(p.hexBuf)
				p.hexLen = 0
				p.strState = strNormal
				if p.highSurrogate != 0 {
					if u >= 0xDC00 && u <= 0xDFFF {
						p.strBuilder.WriteRune(utf16.DecodeRune(p.highSurrogate, u))
						p.highSurrogate = 0
					} else {
						p.strBuilder.WriteRune(utf8.RuneError)
						p.highSurrogate = 0
						if u >= 0xD800 && u <= 0xDBFF {
							p.highSurrogate = u
						} else {
							p.strBuilder.WriteRune(u)
						}
					}
				} else if u >= 0xD800 && u <= 0xDBFF {
					p.highSurrogate = u
				} else if u >= 0xDC00 && u <= 0xDFFF {
					p.strBuilder.WriteRune(utf8.RuneError)
				} else {
					p.strBuilder.WriteRune(u)
				}
			}
		}
	}
	return i
}

func isHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func hexValue(b byte) rune {
	switch {
	case b >= '0' && b <= '9':
		return rune(b - '0')
	case b >= 'a' && b <= 'f':
		return rune(b-'a') + 10
	default:
		return rune(b-'A') + 10
	}
}

func parseHex4(buf [4]byte) rune {
	return hexValue(buf[0])<<12 | hexValue(buf[1])<<8 | hexValue(buf[2])<<4 | hexValue(buf[3])
}

func (p *jsonPrefixParser) consumeLiteral(delta string, i int) int {
	for i < len(delta) && p.litPos < len(p.litTarget) {
		if delta[i] != p.litTarget[p.litPos] {
			p.failed = true
			return len(delta)
		}
		p.litPos++
		i++
	}
	if p.litPos == len(p.litTarget) {
		var val any
		switch p.litTarget {
		case "true":
			val = true
		case "false":
			val = false
		case "null":
			val = nil
		}
		p.inLiteral = false
		p.attachValue(val, false)
		p.frames[len(p.frames)-1].expect = expectCommaOrEnd
	}
	return i
}

func (p *jsonPrefixParser) startNumber(first byte, state prefixNumState) {
	p.inNumber = true
	p.numState = state
	p.numBuf = append(p.numBuf[:0], first)
}

func (p *jsonPrefixParser) numberComplete() bool {
	switch p.numState {
	case numZero, numInt, numFrac, numExpDigits:
		return true
	default:
		return false
	}
}

func (p *jsonPrefixParser) consumeNumber(delta string, i int) int {
	for i < len(delta) {
		b := delta[i]
		if isJSONSpace(b) || b == ',' || b == '}' || b == ']' {
			if !p.numberComplete() {
				p.failed = true
				return len(delta)
			}
			val, err := strconv.ParseFloat(string(p.numBuf), 64)
			if err != nil {
				p.failed = true
				return len(delta)
			}
			p.inNumber = false
			p.attachValue(val, false)
			p.frames[len(p.frames)-1].expect = expectCommaOrEnd
			return i
		}
		if len(p.numBuf) >= maxPrefixNumLen {
			p.failed = true
			return len(delta)
		}
		switch p.numState {
		case numAfterMinus:
			if b == '0' {
				p.numState = numZero
			} else if b >= '1' && b <= '9' {
				p.numState = numInt
			} else {
				p.failed = true
				return len(delta)
			}
		case numZero:
			if b == '.' {
				p.numState = numDot
			} else if b == 'e' || b == 'E' {
				p.numState = numExp
			} else {
				p.failed = true
				return len(delta)
			}
		case numInt:
			if b >= '0' && b <= '9' {
				// remain in numInt
			} else if b == '.' {
				p.numState = numDot
			} else if b == 'e' || b == 'E' {
				p.numState = numExp
			} else {
				p.failed = true
				return len(delta)
			}
		case numDot:
			if b >= '0' && b <= '9' {
				p.numState = numFrac
			} else {
				p.failed = true
				return len(delta)
			}
		case numFrac:
			if b >= '0' && b <= '9' {
				// remain in numFrac
			} else if b == 'e' || b == 'E' {
				p.numState = numExp
			} else {
				p.failed = true
				return len(delta)
			}
		case numExp:
			if b == '+' || b == '-' {
				p.numState = numExpSign
			} else if b >= '0' && b <= '9' {
				p.numState = numExpDigits
			} else {
				p.failed = true
				return len(delta)
			}
		case numExpSign:
			if b >= '0' && b <= '9' {
				p.numState = numExpDigits
			} else {
				p.failed = true
				return len(delta)
			}
		case numExpDigits:
			if b >= '0' && b <= '9' {
				// remain in numExpDigits
			} else {
				p.failed = true
				return len(delta)
			}
		}
		p.numBuf = append(p.numBuf, b)
		i++
	}
	return i
}
