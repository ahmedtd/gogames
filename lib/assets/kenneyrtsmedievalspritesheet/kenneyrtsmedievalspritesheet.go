// Package kenneyrtsmedievalspritesheet is Kenney's RTS Medieval sprite sheet, loaded at runtime from
// kenneyrtsmedievalspritesheet/ in the data directory (datadir).
package kenneyrtsmedievalspritesheet

//go:generate go run github.com/ahmedtd/gogames/tools/genspritepkg --gen-file-name=spritesheet_gen.go --sprite-sheet-proto=../../../data/kenneyrtsmedievalspritesheet/medievalspritesheet.textproto --data-subdir=kenneyrtsmedievalspritesheet --package-name=kenneyrtsmedievalspritesheet
