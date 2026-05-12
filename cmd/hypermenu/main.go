// Command hypermenu is a pure-Go reimplementation of suckless dmenu.
package main

import (
	"fmt"
	"os"
	"strconv"

	"github.com/alexisbchz/hypermenu/internal/menu"
)

const version = "hypermenu-0.1.0 (dmenu-5.4 compatible)"

func usage() {
	fmt.Fprintln(os.Stderr,
		"usage: hypermenu [-bfiv] [-l lines] [-p prompt] [-fn font] [-m monitor]\n"+
			"                 [-nb color] [-nf color] [-sb color] [-sf color]\n"+
			"                 [-ob color] [-of color] [-w windowid]")
	os.Exit(1)
}

func main() {
	cfg := menu.DefaultConfig()

	args := os.Args[1:]
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "-v":
			fmt.Println(version)
			os.Exit(0)
		case "-b":
			cfg.TopBar = false
		case "-f":
			cfg.Fast = true
		case "-i":
			cfg.CaseInsensitive = true
		default:
			if i+1 >= len(args) {
				usage()
			}
			val := args[i+1]
			switch a {
			case "-l":
				n, err := strconv.Atoi(val)
				if err != nil || n < 0 {
					usage()
				}
				cfg.Lines = n
			case "-m":
				n, err := strconv.Atoi(val)
				if err != nil {
					usage()
				}
				cfg.Monitor = n
			case "-p":
				cfg.Prompt = val
			case "-fn":
				cfg.Font = val
			case "-nb":
				cfg.Colors[menu.SchemeNorm][menu.ColBg] = val
			case "-nf":
				cfg.Colors[menu.SchemeNorm][menu.ColFg] = val
			case "-sb":
				cfg.Colors[menu.SchemeSel][menu.ColBg] = val
			case "-sf":
				cfg.Colors[menu.SchemeSel][menu.ColFg] = val
			case "-ob":
				cfg.Colors[menu.SchemeOut][menu.ColBg] = val
			case "-of":
				cfg.Colors[menu.SchemeOut][menu.ColFg] = val
			case "-w":
				id, err := strconv.ParseUint(val, 0, 32)
				if err != nil {
					usage()
				}
				cfg.EmbedWindow = uint32(id)
			default:
				usage()
			}
			i++
		}
	}

	if err := menu.Run(cfg); err != nil {
		if err == menu.ErrCancelled {
			os.Exit(1)
		}
		fmt.Fprintln(os.Stderr, "hypermenu:", err)
		os.Exit(1)
	}
}
