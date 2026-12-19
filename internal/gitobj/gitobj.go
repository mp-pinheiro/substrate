package gitobj

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/mp-pinheiro/substrate/internal/fastio"
)

type Status int

const (
	Unsupported Status = iota
	Found
	Absent
)

const (
	maxObject = 8 << 20
	maxPacks  = 32
	maxDepth  = 64
	sumLen    = 20
)

const (
	typeCommit   = 1
	typeTree     = 2
	typeBlob     = 3
	typeTag      = 4
	typeOfsDelta = 6
	typeRefDelta = 7
)

var errUnsupported = errors.New("gitobj: unsupported repository layout")

var unsupportedEnv = []string{
	"GIT_DIR", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_NAMESPACE", "GIT_REPLACE_REF_BASE", "GIT_NO_REPLACE_OBJECTS", "GIT_GRAFT_FILE",
}

type cached struct {
	kind int
	body []byte
}

type Repo struct {
	dir        string
	packs      []string
	packsKnown bool
	headID     string
	headSet    bool
	objects    map[string]cached
	checked    map[string]bool
	inflate    io.ReadCloser
}

func (r *Repo) inflater(src io.Reader) (io.Reader, error) {
	if r.inflate == nil {
		reader, err := zlib.NewReader(src)
		if err != nil {
			return nil, errUnsupported
		}
		r.inflate = reader
		return reader, nil
	}
	if err := r.inflate.(zlib.Resetter).Reset(src, nil); err != nil {
		return nil, errUnsupported
	}
	return r.inflate, nil
}

func Open(root string) (*Repo, bool) {
	if _, err := exec.LookPath("git"); err != nil {
		return nil, false
	}
	for _, name := range unsupportedEnv {
		if _, set := os.LookupEnv(name); set {
			return nil, false
		}
	}
	dir := filepath.Join(root, ".git")
	for _, part := range []string{"", "objects", "refs"} {
		if info, err := os.Lstat(filepath.Join(dir, part)); err != nil || !info.IsDir() {
			return nil, false
		}
	}
	for _, rel := range []string{"objects/info/alternates", "refs/replace", "info/grafts", "shallow"} {
		if _, err := os.Lstat(filepath.Join(dir, rel)); !errors.Is(err, fs.ErrNotExist) {
			return nil, false
		}
	}
	if packed, err := fastio.ReadFile(filepath.Join(dir, "packed-refs")); err == nil {
		if bytes.Contains(packed, []byte("refs/replace/")) {
			return nil, false
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, false
	}
	return &Repo{dir: dir, objects: map[string]cached{}, checked: map[string]bool{}}, true
}

func (r *Repo) packList() []string {
	if !r.packsKnown {
		r.packsKnown = true
		if packs, err := filepath.Glob(filepath.Join(r.dir, "objects", "pack", "*.idx")); err == nil && len(packs) <= maxPacks {
			r.packs = packs
		}
	}
	return r.packs
}

func (r *Repo) HeadBlob(path string) ([]byte, Status) {
	if !r.headSet {
		r.headID, _ = r.head()
		r.headSet = true
	}
	if r.headID == "" {
		return nil, Unsupported
	}
	return r.BlobAt(r.headID, path)
}

func (r *Repo) head() (string, bool) {
	head, err := fastio.ReadFile(filepath.Join(r.dir, "HEAD"))
	if err != nil {
		return "", false
	}
	text := strings.TrimSuffix(string(head), "\n")
	ref, symbolic := strings.CutPrefix(text, "ref: ")
	if !symbolic {
		return text, isHex(text)
	}
	if !strings.HasPrefix(ref, "refs/") || strings.Contains(ref, "..") {
		return "", false
	}
	loose, err := fastio.ReadFile(filepath.Join(r.dir, filepath.FromSlash(ref)))
	if err == nil {
		id := strings.TrimSuffix(string(loose), "\n")
		return id, isHex(id)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", false
	}
	return r.packedRef(ref)
}

func (r *Repo) packedRef(ref string) (string, bool) {
	packed, err := fastio.ReadFile(filepath.Join(r.dir, "packed-refs"))
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(string(packed), "\n") {
		if id, name, found := strings.Cut(line, " "); found && name == ref && isHex(id) {
			return id, true
		}
		if strings.HasPrefix(line, "refs/replace/") || strings.Contains(line, " refs/replace/") {
			return "", false
		}
	}
	return "", false
}

func isHex(id string) bool {
	if len(id) != 2*sumLen {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func (r *Repo) BlobAt(commit, path string) ([]byte, Status) {
	kind, body, err := r.object(commit, 0)
	if err != nil || kind != typeCommit {
		return nil, Unsupported
	}
	treeLine, _, _ := bytes.Cut(body, []byte("\n"))
	tree, ok := bytes.CutPrefix(treeLine, []byte("tree "))
	if !ok || !isHex(string(tree)) {
		return nil, Unsupported
	}
	id := string(tree)
	parts := strings.Split(path, "/")
	for depth, part := range parts {
		kind, body, err := r.object(id, 0)
		if err != nil || kind != typeTree {
			return nil, Unsupported
		}
		mode, next, found, ok := treeEntry(body, part)
		if !ok {
			return nil, Unsupported
		}
		if !found {
			return nil, Absent
		}
		last := depth == len(parts)-1
		if last && mode != "100644" && mode != "100755" || !last && mode != "40000" {
			return nil, Unsupported
		}
		id = next
	}
	kind, blob, err := r.object(id, 0)
	if err != nil || kind != typeBlob {
		return nil, Unsupported
	}
	return blob, Found
}

func treeEntry(tree []byte, name string) (mode, id string, found, ok bool) {
	var previous []byte
	for len(tree) != 0 {
		space := bytes.IndexByte(tree, ' ')
		if space < 0 {
			return "", "", false, false
		}
		nul := bytes.IndexByte(tree[space:], 0)
		if nul < 0 || len(tree) < space+nul+1+sumLen {
			return "", "", false, false
		}
		entryName := tree[space+1 : space+nul]
		key := append(append([]byte{}, entryName...), 0)
		if string(tree[:space]) == "40000" {
			key[len(key)-1] = '/'
		}
		if previous != nil && bytes.Compare(previous, key) >= 0 {
			return "", "", false, false
		}
		previous = key
		if string(entryName) == name && !found {
			mode, id, found = string(tree[:space]), hex.EncodeToString(tree[space+nul+1:space+nul+1+sumLen]), true
		}
		tree = tree[space+nul+1+sumLen:]
	}
	return mode, id, found, true
}

func (r *Repo) object(id string, depth int) (int, []byte, error) {
	if hit, ok := r.objects[id]; ok {
		return hit.kind, hit.body, nil
	}
	kind, body, err := r.readObject(id, depth)
	if err == nil && (kind == typeCommit || kind == typeTree) {
		r.objects[id] = cached{kind: kind, body: body}
	}
	return kind, body, err
}

func (r *Repo) readObject(id string, depth int) (int, []byte, error) {
	if depth > maxDepth || !isHex(id) {
		return 0, nil, errUnsupported
	}
	loose := filepath.Join(r.dir, "objects", id[:2], id[2:])
	if data, err := fastio.ReadFile(loose); err == nil {
		return r.parseLoose(data)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return 0, nil, errUnsupported
	}
	raw, _ := hex.DecodeString(id)
	for _, idx := range r.packList() {
		offset, found, err := lookupIndex(idx, raw)
		if err != nil {
			return 0, nil, err
		}
		if found {
			if !r.packUsable(idx) {
				return 0, nil, errUnsupported
			}
			return r.packed(strings.TrimSuffix(idx, ".idx")+".pack", offset, depth)
		}
	}
	return 0, nil, errUnsupported
}

func (r *Repo) parseLoose(data []byte) (int, []byte, error) {
	reader, err := r.inflater(bytes.NewReader(data))
	if err != nil {
		return 0, nil, err
	}
	body, err := io.ReadAll(io.LimitReader(reader, maxObject+64))
	if err != nil {
		return 0, nil, errUnsupported
	}
	header, content, ok := bytes.Cut(body, []byte{0})
	if !ok || len(content) > maxObject {
		return 0, nil, errUnsupported
	}
	name, _, _ := bytes.Cut(header, []byte(" "))
	switch string(name) {
	case "commit":
		return typeCommit, content, nil
	case "tree":
		return typeTree, content, nil
	case "blob":
		return typeBlob, content, nil
	}
	return 0, nil, errUnsupported
}

func lookupIndex(path string, sum []byte) (int64, bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, false, errUnsupported
	}
	defer func() { _ = file.Close() }()
	head := make([]byte, 8+256*4)
	if _, err := file.ReadAt(head, 0); err != nil || !bytes.Equal(head[:8], []byte{0xff, 't', 'O', 'c', 0, 0, 0, 2}) {
		return 0, false, errUnsupported
	}
	fanout := func(i int) int64 { return int64(binary.BigEndian.Uint32(head[8+4*i:])) }
	total := fanout(255)
	lo, hi := int64(0), fanout(int(sum[0]))
	if sum[0] > 0 {
		lo = fanout(int(sum[0]) - 1)
	}
	table := int64(len(head))
	entry := make([]byte, sumLen)
	for lo < hi {
		mid := (lo + hi) / 2
		if _, err := file.ReadAt(entry, table+mid*sumLen); err != nil {
			return 0, false, errUnsupported
		}
		switch cmp := bytes.Compare(entry, sum); {
		case cmp == 0:
			return indexOffset(file, table, total, mid)
		case cmp < 0:
			lo = mid + 1
		default:
			hi = mid
		}
	}
	return 0, false, nil
}

func indexOffset(file *os.File, table, total, position int64) (int64, bool, error) {
	offsets := table + total*sumLen + total*4
	word := make([]byte, 4)
	if _, err := file.ReadAt(word, offsets+position*4); err != nil {
		return 0, false, errUnsupported
	}
	value := int64(binary.BigEndian.Uint32(word))
	if value&0x80000000 == 0 {
		return value, true, nil
	}
	large := make([]byte, 8)
	if _, err := file.ReadAt(large, offsets+total*4+(value&0x7fffffff)*8); err != nil {
		return 0, false, errUnsupported
	}
	return int64(binary.BigEndian.Uint64(large)), true, nil
}
