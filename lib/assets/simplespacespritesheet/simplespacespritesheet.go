// Package simplespacespritesheet is Kenney's Simple Space sprite sheet, loaded at runtime from
// simplespacespritesheet/ in the data directory (datadir).
package simplespacespritesheet

//go:generate go run github.com/ahmedtd/gogames/tools/genspritepkg --gen-file-name=spritesheet_gen.go --sprite-sheet-proto=../../../data/simplespacespritesheet/simplespace.textproto --data-subdir=simplespacespritesheet --package-name=simplespacespritesheet
