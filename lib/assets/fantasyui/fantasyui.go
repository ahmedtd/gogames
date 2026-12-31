// Package fantasyui is the Fantasy UI sprite sheet, loaded at runtime from
// fantasyui/ in the data directory (datadir).
package fantasyui

//go:generate go run github.com/ahmedtd/gogames/tools/genspritepkg --gen-file-name=spritesheet_gen.go --sprite-sheet-proto=../../../data/fantasyui/fantasyui.textproto --data-subdir=fantasyui --package-name=fantasyui
