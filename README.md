# hypermenu

> a dmenu recreation in go

## Installation

```bash
go install github.com/alexisbchz/hypermenu/cmd/hypermenu@latest
```

Install the `hypermenu_run` launcher wrapper alongside it:

```bash
install -m 755 hypermenu_run ~/.local/bin/hypermenu_run
```

## Usage

```
hypermenu [-bfiv] [-l lines] [-p prompt] [-fn font] [-m monitor]
          [-nb color] [-nf color] [-sb color] [-sf color]
          [-ob color] [-of color] [-w windowid]
```

To use as a program launcher (drop-in replacement for `dmenu_run` in i3, etc.):

```bash
hypermenu_run
```

## License

[MIT](./LICENSE)

