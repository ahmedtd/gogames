package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"path/filepath"

	"github.com/ahmedtd/gogames/games/sandgrid/renderer"
	"github.com/ahmedtd/gogames/games/sandgrid/world"
	"github.com/ahmedtd/gogames/lib/datadir"
	"github.com/ahmedtd/gogames/lib/resource/loader"

	"github.com/hajimehoshi/ebiten/v2"
)

// Dependency on ebitengine pulls in glfw, etc.
//
// For now, run with:
//
//     go run ./games/sandgrid/cmd/sandgrid

var dataDir = datadir.Flag(nil)

func main() {
	flag.Parse()

	if err := do(); err != nil {
		log.Fatalf("Error: %v", err)
	}
}

func do() error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	loader, err := loader.New(filepath.Join(*dataDir, "sandgrid"))
	if err != nil {
		return fmt.Errorf("while creating resource loader: %w", err)
	}

	world := world.New(128, 128)

	renderer, err := renderer.New(world, loader)
	if err != nil {
		return fmt.Errorf("while creating renderer: %w", err)
	}

	go world.Run(ctx)

	ebiten.SetWindowResizingMode(ebiten.WindowResizingModeEnabled)
	ebiten.SetWindowSize(640, 480)
	ebiten.SetWindowTitle("SandGrid")
	if err := ebiten.RunGame(renderer); err != nil {
		return fmt.Errorf("while running game: %w", err)
	}

	return nil
}
