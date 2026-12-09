package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/pantacor/lawgate/gosource"
	"github.com/pantacor/lawgate/inventory"
	"github.com/pantacor/lawgate/lawslock"
	"github.com/pantacor/lawgate/rulechanges"
)

var errProofLockOff = errors.New("the proof lock is off (proof_lock is false in " + inventory.Filename + "): there is no lock to write")

func lockCommand(arguments []string, output io.Writer) error {
	flags := flag.NewFlagSet("lock", flag.ContinueOnError)
	rootFlag := flags.String("root", ".", "repository root")
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("lock accepts flags only")
	}
	root, err := gosource.CanonicalRoot(*rootFlag)
	if err != nil {
		return err
	}
	config, err := inventory.Load(root)
	if err != nil {
		return err
	}
	if !config.ProofLockOn() {
		return errProofLockOff
	}
	read := checkedSource(root)
	laws, err := lawslock.Collect(config, read)
	if err != nil {
		return err
	}
	lock, err := lawslock.Build(root, laws, read)
	if err != nil {
		return err
	}
	if err := writeProofLock(root, config.LockPath(), lock); err != nil {
		return err
	}
	_, err = fmt.Fprintln(output, config.LockPath())
	return err
}

func checkedSource(root string) lawslock.Reader {
	return func(name string) ([]byte, error) {
		if err := refuseLinkedPath(root, name); err != nil {
			return nil, err
		}
		if err := requireFile(root, name); err != nil {
			return nil, err
		}
		return os.ReadFile(filepath.Join(root, name))
	}
}

func writeProofLock(root, name string, lock lawslock.Lock) error {
	previous, err := lockDestination(root, name)
	if err != nil {
		return err
	}
	lock.PreserveRemovalApprovals(previous)
	data, err := lock.Encode()
	if err != nil {
		return err
	}
	path := filepath.Join(root, name)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".lawgate-lock-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err := os.Chmod(file.Name(), 0644); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func lockDestination(root, name string) (lawslock.Lock, error) {
	data, err := checkedSource(root)(name)
	if errors.Is(err, fs.ErrNotExist) {
		return lawslock.Lock{}, nil
	}
	if err != nil {
		return lawslock.Lock{}, err
	}
	lock, err := lawslock.Decode(data)
	if err != nil {
		return lock, fmt.Errorf("%s: refusing to replace a file that is not a proof lock: %w", name, err)
	}
	return lock, nil
}

// checkAnchoredProofs checks the proof lock and, with a base, replays the
// base proofs. It returns the notes for the summary.
func checkAnchoredProofs(root, base string, config inventory.Config, result *moduleResult) []string {
	if !config.ProofLockOn() {
		return checkLockOff(root, base, config.LockPath(), result)
	}
	read := checkedSource(root)
	laws, collectErr := lawslock.Collect(config, read)
	name := config.LockPath()
	data, err := read(name)
	missing := errors.Is(err, fs.ErrNotExist)
	// Existing local inventories may opt in by naming a subject or a gap.
	legacy := config.Lock == "" && base == "" && !slices.ContainsFunc(laws, requiresLock)
	if missing && legacy {
		return nil
	}
	checkProofLock(root, name, data, laws, errors.Join(err, collectErr), result)
	if base != "" && collectErr == nil {
		checkBaseProofs(root, base, laws, data, result)
	}
	return nil
}

// checkLockOff notes that the proof lock is off. It fails a lock file left
// behind, which nothing checks any more, and a change checked against a
// base that keeps the lock on: a change may not turn the lock off for
// itself.
func checkLockOff(root, base, name string, result *moduleResult) []string {
	if problem := lockOffProblem(root, base, name); problem != "" {
		result.Verdicts = append(result.Verdicts, verdict{Name: "proof lock", Status: failed, Detail: problem})
		return nil
	}
	return []string{fmt.Sprintf("The proof lock is off (proof_lock is false in %s): no lock is checked and no base proof is replayed.", inventory.Filename)}
}

func lockOffProblem(root, base, name string) string {
	_, statErr := os.Lstat(filepath.Join(root, name))
	if statErr == nil {
		return fmt.Sprintf("%s: the proof lock is off (proof_lock is false in %s), so this file is not checked; delete it, or turn the lock on", name, inventory.Filename)
	}
	if !errors.Is(statErr, fs.ErrNotExist) {
		return fmt.Sprintf("%s: %v", name, statErr)
	}
	if base == "" {
		return ""
	}
	keeps, err := baseKeepsLock(root, base)
	if err != nil {
		return fmt.Sprintf("reading %s at %s: %v", inventory.Filename, base, err)
	}
	if keeps {
		return fmt.Sprintf("this change turns the proof lock off, but %s keeps it on at %s, so --base would replay nothing: check the change that turns it off without --base, and have the owner review it", inventory.Filename, base)
	}
	return ""
}

// baseKeepsLock reports whether the base commit's lawgate.json keeps the
// proof lock on. A base without lawgate.json has no lock to keep; any other
// read error is returned, so the check fails closed.
func baseKeepsLock(root, base string) (bool, error) {
	keeps := false
	err := rulechanges.ReadSnapshot(root, base, func(read func(string) ([]byte, error)) error {
		data, readErr := read(inventory.Filename)
		if errors.Is(readErr, fs.ErrNotExist) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
		config, err := inventory.Decode(bytes.NewReader(data))
		keeps = err == nil && config.ProofLockOn()
		return err
	})
	return keeps, err
}

func requiresLock(law lawslock.Law) bool {
	declared := len(law.Subjects) != 0 || law.SubjectGap != ""
	return len(law.Tests) != 0 && declared
}

func checkProofLock(root, name string, data []byte, laws []lawslock.Law, err error, result *moduleResult) {
	const phase = "proof lock"
	if err != nil {
		result.Verdicts = append(result.Verdicts, verdict{phase, failed, fmt.Sprintf("%s: %v (run lawgate lock; the update needs the owner's review)", name, err)})
		return
	}
	locked, err := lawslock.Decode(data)
	if err != nil {
		result.Verdicts = append(result.Verdicts, verdict{phase, failed, fmt.Sprintf("%s: %v", name, err)})
		return
	}
	current, err := lawslock.Build(root, laws, checkedSource(root))
	if err != nil {
		result.Verdicts = append(result.Verdicts, verdict{phase, failed, err.Error()})
		return
	}
	problems := lawslock.Compare(locked, current, name)
	for _, problem := range problems {
		result.Verdicts = append(result.Verdicts, verdict{phase, failed, problem.Error()})
	}
	if len(problems) == 0 {
		result.Verdicts = append(result.Verdicts, verdict{phase, passed, name})
	}
}
