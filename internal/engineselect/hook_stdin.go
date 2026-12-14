package engineselect

import (
	"fmt"
	"io"
	"os"
	"syscall"

	"github.com/mp-pinheiro/substrate/internal/kitver"
)

func MaybeWithModernSessionPin(args []string, running string) (int, bool) {
	if os.Getenv(GuardEnv) != "" {
		return 0, false
	}
	cwd, err := os.Getwd()
	if err != nil {
		return 0, false
	}
	_, vendor, present := findVendor(cwd)
	if !present || kitver.ParseMajor(vendor.Version) < 1 || Accepts(vendor.Source, vendor.Version, running) {
		return 0, false
	}
	return Maybe(args, running)
}

func MaybeWithHookStdin(args []string, running string, payload []byte) (int, bool) {
	if os.Getenv(GuardEnv) != "" {
		return 0, false
	}
	bin, strict, err := selectEngine(running, false)
	if err == nil && bin != "" {
		err = execWithHookStdin(bin, args, payload)
	}
	if err == nil {
		return 0, false
	}
	if strict {
		fmt.Fprintf(os.Stderr, "substrate-engine: %v\n", err)
		return ExitNoEngine, true
	}
	fmt.Fprintf(os.Stderr, "substrate-engine: %v; continuing with engine %s\n", err, running)
	return 0, false
}

func execWithHookStdin(bin string, args []string, payload []byte) error {
	stdin, err := os.CreateTemp("", "substrate-hook-stdin-")
	if err != nil {
		return fmt.Errorf("create stdin for %s: %w", bin, err)
	}
	defer func() { _ = stdin.Close() }()
	if err := os.Remove(stdin.Name()); err != nil {
		return fmt.Errorf("unlink stdin for %s: %w", bin, err)
	}
	if _, err := stdin.Write(payload); err != nil {
		return fmt.Errorf("restore stdin for %s: %w", bin, err)
	}
	if _, err := stdin.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewind stdin for %s: %w", bin, err)
	}
	if err := syscall.Dup3(int(stdin.Fd()), int(os.Stdin.Fd()), 0); err != nil {
		return fmt.Errorf("replace stdin for %s: %w", bin, err)
	}
	return fmt.Errorf("exec %s: %w", bin, syscall.Exec(bin, append([]string{bin}, args...), append(os.Environ(), GuardEnv+"=1")))
}
