package kitver

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type release struct {
	core       [3]uint64
	prerelease []string
}

func parse(version string) (release, error) {
	var r release
	invalid := fmt.Errorf("%q is not a version like 1.2.3", version)
	number, _, _ := strings.Cut(version, "+")
	core, prerelease, pre := strings.Cut(number, "-")
	parts := strings.Split(core, ".")
	if len(parts) != len(r.core) {
		return r, invalid
	}
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil {
			return r, invalid
		}
		r.core[i] = n
	}
	if !pre {
		return r, nil
	}
	r.prerelease = strings.Split(prerelease, ".")
	for _, identifier := range r.prerelease {
		if identifier == "" || strings.ContainsFunc(identifier, notIdentifier) {
			return r, invalid
		}
	}
	return r, nil
}

func notIdentifier(c rune) bool {
	return c != '-' && (c < '0' || c > '9') && (c < 'A' || c > 'Z') && (c < 'a' || c > 'z')
}

func Valid(version string) bool {
	_, err := parse(version)
	return err == nil
}

func Compare(a, b string) (int, error) {
	x, err := parse(a)
	if err != nil {
		return 0, err
	}
	y, err := parse(b)
	if err != nil {
		return 0, err
	}
	if order := slices.Compare(x.core[:], y.core[:]); order != 0 {
		return order, nil
	}
	if len(x.prerelease) == 0 || len(y.prerelease) == 0 {
		return cmp.Compare(len(y.prerelease), len(x.prerelease)), nil
	}
	return slices.CompareFunc(x.prerelease, y.prerelease, compareIdentifiers), nil
}

func compareIdentifiers(a, b string) int {
	x, errA := strconv.ParseUint(a, 10, 64)
	y, errB := strconv.ParseUint(b, 10, 64)
	switch {
	case errA == nil && errB == nil:
		return cmp.Compare(x, y)
	case errA == nil:
		return -1
	case errB == nil:
		return 1
	}
	return cmp.Compare(a, b)
}
