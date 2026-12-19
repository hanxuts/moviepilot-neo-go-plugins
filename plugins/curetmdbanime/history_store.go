package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const historyStateFile = "correction-state.json"

// The SDK assigns this private directory; no host database or credential file is opened.
func loadState(dataDir string) (persistedState, bool, error) {
	var state persistedState
	if dataDir == "" {
		return state, false, nil
	}
	file, err := os.Open(filepath.Join(dataDir, historyStateFile))
	if errors.Is(err, os.ErrNotExist) {
		return state, false, nil
	}
	if err != nil {
		return state, false, err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	if err = decoder.Decode(&state); err != nil {
		return state, false, err
	}
	var trailing any
	if err = decoder.Decode(&trailing); err != io.EOF {
		return state, false, fmt.Errorf("修正历史包含尾随数据")
	}
	return state, true, nil
}

// Atomic replacement avoids the host KV bridge's 8 MiB per-request ceiling.
func storeState(dataDir string, state persistedState) error {
	if dataDir == "" {
		return fmt.Errorf("宿主未分配插件私有数据目录")
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dataDir, ".correction-state-*")
	if err != nil {
		return err
	}
	defer func() { _ = temp.Close(); _ = os.Remove(temp.Name()) }()
	if err = json.NewEncoder(temp).Encode(state); err != nil {
		return err
	}
	if err = temp.Sync(); err != nil {
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	if err = os.Rename(temp.Name(), filepath.Join(dataDir, historyStateFile)); err != nil {
		return err
	}
	dir, err := os.Open(dataDir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
