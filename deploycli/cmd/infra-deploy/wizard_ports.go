package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"gopkg.in/yaml.v3"
)

type portRegistry struct {
	Version      int            `yaml:"version"`
	First        int            `yaml:"firstPort"`
	Last         int            `yaml:"lastPort"`
	Repositories map[string]int `yaml:"repositories"`
}

type portOptions struct {
	temporary, reserve int
	release            bool
}

func validPort(n int) bool { return n >= 1024 && n <= 65535 }

func readPortRegistry(path string) (portRegistry, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return portRegistry{1, 18400, 18999, map[string]int{}}, nil
	}
	var index portRegistry
	if err != nil {
		return index, err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&index); err != nil {
		return index, err
	}
	if decoder.Decode(new(any)) != io.EOF || index.Version != 1 || !validPort(index.First) || !validPort(index.Last) || index.First > index.Last || index.Repositories == nil {
		return index, errors.New("invalid wizard port registry or range")
	}
	used := make(map[int]string)
	for repo, port := range index.Repositories {
		if !pattern(`^[a-z0-9_.-]+/[a-z0-9_.-]+$`, repo) || !validPort(port) {
			return index, fmt.Errorf("invalid wizard reservation %q on %d", repo, port)
		}
		if other := used[port]; other != "" {
			return index, fmt.Errorf("port %d is reserved for both %s and %s", port, other, repo)
		}
		used[port] = repo
	}
	return index, nil
}

func (p portRegistry) save(path string) error {
	data, err := yaml.Marshal(p)
	if err != nil {
		return err
	}
	return atomicWrite(path, data)
}

func bindWizard(ctx context.Context, port int) (net.Listener, error) {
	var lc net.ListenConfig
	return lc.Listen(ctx, "tcp4", "127.0.0.1:"+strconv.Itoa(port))
}

func wizardPortDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".infra-composer", ".ports")
	return dir, privateDirectory(dir)
}

// Only a default launch in the same checkout can reuse an existing browser.
// The running process retains the private URL. A second launch sends an empty
// request file, and never receives a session credential.
func claimWizard(root, repository string) (string, func(), error) {
	dir, err := wizardPortDir()
	if err != nil {
		return "", nil, err
	}
	id := sha256.Sum256([]byte(strings.ToLower(repository) + "\x00" + root))
	path := filepath.Join(dir, fmt.Sprintf("%x.open", id))
	lock := flock.New(path + ".lock")
	ok, err := lock.TryLock()
	if err != nil {
		return "", nil, err
	}
	if !ok {
		lock.Close()
		return "", nil, atomicWrite(path, nil)
	}
	return path, func() { os.Remove(path); lock.Close() }, nil
}

// Serialize the read, bind and atomic update across processes. Keep the actual
// socket open until Serve exits, so no other process can win a probe/bind race.
func wizardListener(ctx context.Context, repository string, opts portOptions) (net.Listener, error) {
	dir, err := wizardPortDir()
	if err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(dir, "index.lock"))
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ok, err := lock.TryLockContext(wait, 25*time.Millisecond)
	if err != nil {
		return nil, fmt.Errorf("lock wizard port registry: %w", err)
	}
	if !ok {
		return nil, errors.New("wizard port registry busy")
	}
	defer lock.Close()
	path := filepath.Join(dir, "index.yaml")
	index, err := readPortRegistry(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	repo := strings.ToLower(repository)
	saved := index.Repositories[repo]
	if opts.release {
		if saved == 0 {
			return nil, nil
		}
		socket, err := bindWizard(ctx, saved)
		if err != nil {
			return nil, fmt.Errorf("cannot release busy port %d: %w", saved, err)
		}
		defer socket.Close()
		delete(index.Repositories, repo)
		return nil, index.save(path)
	}
	used := make(map[int]string)
	for name, port := range index.Repositories {
		used[port] = name
	}
	requested := opts.temporary
	if opts.reserve != 0 {
		requested = opts.reserve
	}
	var listener net.Listener
	if requested != 0 {
		if other := used[requested]; other != "" && other != repo {
			return nil, fmt.Errorf("port %d is reserved for %s", requested, other)
		}
		listener, err = bindWizard(ctx, requested)
		if err != nil {
			return nil, fmt.Errorf("requested wizard port %d unavailable: %w", requested, err)
		}
	} else {
		if saved != 0 {
			if listener, err = bindWizard(ctx, saved); err == nil {
				return listener, nil
			}
		}
		for port := index.First; port <= index.Last; port++ {
			if used[port] != "" {
				continue
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if listener, err = bindWizard(ctx, port); err == nil {
				break
			}
		}
		if listener == nil {
			return nil, fmt.Errorf("no available wizard ports in %d–%d; use --server --port N or change %s", index.First, index.Last, path)
		}
	}
	actual := listener.Addr().(*net.TCPAddr).Port
	if opts.temporary == 0 && (saved == 0 || opts.reserve != 0) {
		index.Repositories[repo] = actual
		if err := index.save(path); err != nil {
			listener.Close()
			return nil, fmt.Errorf("save %s: %w", path, err)
		}
	} else if requested == 0 {
		fmt.Fprintf(os.Stderr, "Reserved port %d is busy. Using %d for this session only. Use --server --reserve-port N to change the reservation.\n", saved, actual)
	}
	return listener, nil
}
