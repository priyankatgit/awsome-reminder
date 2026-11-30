// Package ai runs a small instruct model locally with llama.cpp's
// llama-server, for promise checks and summaries. Nothing is sent to any AI
// service.
//
// Like voice, the engine and the model are downloaded only after the user
// agrees, each checked against the SHA-256 pinned here. The engine runs as a
// low-priority subprocess only while there is work, and exits after a minute
// idle, so the model is in memory only around a request.
package ai

import (
	"path"
	"strings"

	"awesome-reminder/internal/voice"
)

// EngineRelease is the pinned llama.cpp release build (published 23 Nov 2026).
const EngineRelease = "b12645"

const engineBase = "https://github.com/ggml-org/llama.cpp/releases/download/" + EngineRelease + "/"

// engines lists the official prebuilt CPU engines, keyed by GOOS/GOARCH.
// The hash is the digest GitHub reports for the release asset, checked
// against a full download.
var engines = map[string]voice.Asset{
	"windows/amd64": {
		Name:    "AI engine",
		URL:     engineBase + "llama-" + EngineRelease + "-bin-win-cpu-x64.zip",
		SHA256:  "8f058fcc9a2648f42a19d0a8f38492efebc64f3f798a76285e249e22274fd5d8",
		Size:    25096869,
		Archive: "zip",
	},
}

// EngineAsset returns the official prebuilt engine for goos/goarch; false
// where the app does not offer local AI.
func EngineAsset(goos, goarch string) (voice.Asset, bool) {
	a, ok := engines[goos+"/"+goarch]
	return a, ok
}

// ModelSpec is the pinned model.
type ModelSpec struct {
	ID    string // stable id, recorded in Status
	Label string // shown in Settings
	File  string // file name under models/
	Asset voice.Asset
	// Memory is the engine's measured peak working set with this model
	// while it answers (bytes), as Settings states it.
	Memory int64
}

// Model is the model the app installs; see the plan's Measurements
// (docs/superpowers/plans/2026-11-29-local-ai.md) for why this one.
var Model = ModelSpec{
	ID:    "llama-3.2-3b-instruct-q4_k_m",
	Label: "Llama 3.2 3B Instruct",
	File:  "Llama-3.2-3B-Instruct-Q4_K_M.gguf",
	Asset: voice.Asset{
		Name:   "AI model",
		URL:    "https://huggingface.co/bartowski/Llama-3.2-3B-Instruct-GGUF/resolve/5ab33fa94d1d04e903623ae72c95d1696f09f9e8/Llama-3.2-3B-Instruct-Q4_K_M.gguf",
		SHA256: "6c1a2b41161032677be168d354123594c0e6e67d2b9227c84f296ad037c728ff",
		Size:   2019377696,
	},
	// Peak working set measured on the user's laptop: 3 916 MB (4096-token
	// context, one slot).
	Memory: 3_900_000_000,
}

// EngineFile reports whether an archive entry is part of the engine we run:
// llama-server, the DLLs beside it and the licence file. The archive's other
// tools are left out.
func EngineFile(p string) bool {
	base := strings.ToLower(path.Base(strings.ReplaceAll(p, "\\", "/")))
	return base == "llama-server.exe" || strings.HasSuffix(base, ".dll") || strings.HasPrefix(base, "license")
}
