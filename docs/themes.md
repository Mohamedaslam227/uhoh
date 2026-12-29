# Add a theme

A theme is one YAML file with colours. You don't need to write Go.

## Try it on your own computer

1. Copy a theme, such as [nord.yaml](../internal/theme/themes/nord.yaml), to
   `~/.config/uhoh/themes/my-theme.yaml`. The file name is the name of the theme.
2. Change the colours.
3. Run `uhoh -demo`, press `T` and choose your theme.

If something is wrong with the file, `uhoh` says what when you quit, and uses the other themes.

## The colours

There is a `dark` and a `light` set. `uhoh` uses the one that fits your terminal's background.
Both are needed. The background itself is always your terminal's own.

| Name | Used for |
|---|---|
| `accent` | keys, titles, and where you are |
| `muted` | less important text |
| `selected` | the background of the highlighted row |
| `on_badge` | text on a coloured background |
| `bad` `warning` `changing` `good` | health, and nothing else |
| `names` | a list, to tell database types and pods apart |

## Share it

1. Put the file in [internal/theme/themes](../internal/theme/themes).
2. Run `go test ./internal/theme`. It also checks that every colour is readable.
3. Open a pull request with a screenshot of `uhoh -demo`. If the colours come from a known
   scheme, add a link to it in a comment at the top of the file.
