package gitobj

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"strings"
)

func (r *Repo) packed(path string, offset int64, depth int) (int, []byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, nil, errUnsupported
	}
	defer func() { _ = file.Close() }()
	return r.packedAt(file, offset, depth)
}

func (r *Repo) packedAt(file *os.File, offset int64, depth int) (int, []byte, error) {
	if depth > maxDepth {
		return 0, nil, errUnsupported
	}
	head := bufio.NewReaderSize(io.NewSectionReader(file, offset, 1<<30), 4096)
	first, err := head.ReadByte()
	if err != nil {
		return 0, nil, errUnsupported
	}
	kind := int(first >> 4 & 7)
	size := int64(first & 15)
	for shift := uint(4); first&0x80 != 0; shift += 7 {
		if first, err = head.ReadByte(); err != nil || shift > 56 {
			return 0, nil, errUnsupported
		}
		size |= int64(first&0x7f) << shift
	}
	if size > maxObject {
		return 0, nil, errUnsupported
	}
	var baseOffset int64
	var baseID string
	switch kind {
	case typeOfsDelta:
		c, err := head.ReadByte()
		if err != nil {
			return 0, nil, errUnsupported
		}
		distance := int64(c & 0x7f)
		for c&0x80 != 0 {
			if c, err = head.ReadByte(); err != nil {
				return 0, nil, errUnsupported
			}
			distance = (distance+1)<<7 | int64(c&0x7f)
		}
		baseOffset = offset - distance
		if distance <= 0 || baseOffset < 0 {
			return 0, nil, errUnsupported
		}
	case typeRefDelta:
		sum := make([]byte, sumLen)
		if _, err := io.ReadFull(head, sum); err != nil {
			return 0, nil, errUnsupported
		}
		baseID = hex.EncodeToString(sum)
	case typeCommit, typeTree, typeBlob, typeTag:
	default:
		return 0, nil, errUnsupported
	}
	inflated, err := r.inflater(head)
	if err != nil {
		return 0, nil, err
	}
	data, err := io.ReadAll(io.LimitReader(inflated, size+1))
	if err != nil || int64(len(data)) != size {
		return 0, nil, errUnsupported
	}
	if kind != typeOfsDelta && kind != typeRefDelta {
		return kind, data, nil
	}
	var baseKind int
	var base []byte
	if kind == typeOfsDelta {
		baseKind, base, err = r.packedAt(file, baseOffset, depth+1)
	} else {
		baseKind, base, err = r.object(baseID, depth+1)
	}
	if err != nil {
		return 0, nil, err
	}
	out, err := applyDelta(base, data)
	return baseKind, out, err
}

func deltaSize(delta []byte) (int64, []byte, bool) {
	var size int64
	for shift := uint(0); ; shift += 7 {
		if len(delta) == 0 || shift > 56 {
			return 0, nil, false
		}
		c := delta[0]
		delta = delta[1:]
		size |= int64(c&0x7f) << shift
		if c&0x80 == 0 {
			return size, delta, true
		}
	}
}

func applyDelta(base, delta []byte) ([]byte, error) {
	sourceSize, delta, ok := deltaSize(delta)
	if !ok || sourceSize != int64(len(base)) {
		return nil, errUnsupported
	}
	targetSize, delta, ok := deltaSize(delta)
	if !ok || targetSize > maxObject {
		return nil, errUnsupported
	}
	var out bytes.Buffer
	out.Grow(int(targetSize))
	for len(delta) != 0 {
		op := delta[0]
		delta = delta[1:]
		switch {
		case op&0x80 != 0:
			var offset, length int64
			for i := uint(0); i < 4; i++ {
				if op&(1<<i) != 0 {
					if len(delta) == 0 {
						return nil, errUnsupported
					}
					offset |= int64(delta[0]) << (8 * i)
					delta = delta[1:]
				}
			}
			for i := uint(0); i < 3; i++ {
				if op&(0x10<<i) != 0 {
					if len(delta) == 0 {
						return nil, errUnsupported
					}
					length |= int64(delta[0]) << (8 * i)
					delta = delta[1:]
				}
			}
			if length == 0 {
				length = 0x10000
			}
			if offset < 0 || offset+length > int64(len(base)) {
				return nil, errUnsupported
			}
			out.Write(base[offset : offset+length])
		case op != 0:
			n := int(op)
			if n > len(delta) {
				return nil, errUnsupported
			}
			out.Write(delta[:n])
			delta = delta[n:]
		default:
			return nil, errUnsupported
		}
	}
	if int64(out.Len()) != targetSize {
		return nil, errUnsupported
	}
	return out.Bytes(), nil
}

func (r *Repo) packUsable(idx string) bool {
	if ok, seen := r.checked[idx]; seen {
		return ok
	}
	ok := verifyPack(idx)
	r.checked[idx] = ok
	return ok
}

func verifyPack(idx string) bool {
	index, err := os.Open(idx)
	if err != nil {
		return false
	}
	defer func() { _ = index.Close() }()
	info, err := index.Stat()
	if err != nil || info.Size() < 8+256*4+2*sumLen {
		return false
	}
	fanout := make([]byte, 4)
	if _, err := index.ReadAt(fanout, 8+255*4); err != nil {
		return false
	}
	recorded := make([]byte, sumLen)
	if _, err := index.ReadAt(recorded, info.Size()-2*sumLen); err != nil {
		return false
	}
	pack, err := os.Open(strings.TrimSuffix(idx, ".idx") + ".pack")
	if err != nil {
		return false
	}
	defer func() { _ = pack.Close() }()
	stat, err := pack.Stat()
	if err != nil || stat.Size() < 12+sumLen {
		return false
	}
	header := make([]byte, 12)
	trailer := make([]byte, sumLen)
	if _, err := pack.ReadAt(header, 0); err != nil {
		return false
	}
	if _, err := pack.ReadAt(trailer, stat.Size()-sumLen); err != nil {
		return false
	}
	version := binary.BigEndian.Uint32(header[4:])
	return bytes.Equal(header[:4], []byte("PACK")) && (version == 2 || version == 3) &&
		binary.BigEndian.Uint32(header[8:]) == binary.BigEndian.Uint32(fanout) && bytes.Equal(trailer, recorded)
}
