package kitver

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func Major(repoRoot string) int {
	data, err := os.ReadFile(filepath.Join(repoRoot, ".substrate", "VERSION"))
	if err != nil {
		return 0
	}
	return ParseMajor(string(data))
}

func ParseMajor(version string) int {
	line, _, _ := strings.Cut(version, "\n")
	head, _, _ := strings.Cut(line, ".")
	if head == "" || strings.TrimLeft(head, "0123456789") != "" {
		return 0
	}
	major, err := strconv.Atoi(head)
	if err != nil {
		return 0
	}
	return major
}
