# voxpolish

voxpolish is a Go CLI built for Voxtype's `output.post_process.command` integration. After speech recognition, Voxtype sends the UTF-8 transcript to voxpolish on stdin and pastes the text it receives on stdout. voxpolish does not record audio or save transcripts.

By default, voxpolish converts the text to Taiwanese Traditional Chinese with OpenCC `s2twp`. With credentials, it then sends the text and prompt to an OpenAI-compatible Chat Completions endpoint and applies `s2tw` to the edited result. Requests may incur charges. Use `--offline` for local conversion only. Review edited text before executing commands.

## Where settings come from

**Edit the external files, not the files in `defaults/`, to customize an installed binary.** On Linux, voxpolish looks in `${XDG_CONFIG_HOME:-$HOME/.config}/voxpolish/` on each invocation. Changes take effect on the next dictation without rebuilding or restarting Voxtype.

**For AI editing in Voxtype, [create `api-key`](#create-the-api-key-file) in that directory** unless the Voxtype process already has `OPENROUTER_API_KEY` set. Copying the defaults does not create this file. Local OpenCC conversion needs no key.

| External file | When present | When absent |
| --- | --- | --- |
| `config.json` | Overrides only the JSON fields you specify. | Uses the embedded [default config](defaults/config.json), including `openai/gpt-4o-mini` via OpenRouter. |
| `prompt.md` | Replaces the entire system prompt for AI editing. | Uses the embedded [default prompt](defaults/prompt.md). |
| `api-key` | Supplies the API key unless a nonempty `OPENROUTER_API_KEY` takes precedence. | Without an environment key, returns the local OpenCC conversion only. |

The `config.json` and `prompt.md` overrides are independent. For example, to change only the model, create `~/.config/voxpolish/config.json` with `{"model":"google/gemini-3.5-flash-lite"}` and leave `prompt.md` absent. The files in `defaults/` are embedded at build time, not read from the checkout at runtime.

`--config /path/to/config.json` requires that exact file and looks for `prompt.md` and `api-key` beside it. A missing explicit config or invalid JSON preserves the original transcript. An empty or unreadable prompt skips AI editing and returns the first OpenCC conversion.

## Build and test

Requires Go 1.22+ and the `opencc` CLI with Taiwan conversion profiles on PATH. No external Go modules. Tests use local HTTP servers and real OpenCC, not paid APIs.

Use a clean checkout of a reviewed commit. For repeatable deployments, pin the full commit ID (`git rev-parse HEAD`) and Go toolchain version. From the checkout root on Linux:

```bash
(
  set -eu
  go test -count=1 ./...
  go vet ./...
  bin="$HOME/.local/bin"
  mkdir -p "$bin"
  tmp=$(mktemp -d "$bin/.voxpolish.XXXXXXXX")
  trap 'rm -rf -- "$tmp"' EXIT
  go build -trimpath -buildvcs=false -o "$tmp/voxpolish" .
  result=$(printf '我们用 OpenRouter API 开发软件。\n' | XDG_CONFIG_HOME="$tmp/config" "$tmp/voxpolish" --offline)
  [[ $result == '我們用 OpenRouter API 開發軟體。' ]]
  dest="$bin/voxpolish"
  [[ ! -L $dest && ( ! -e $dest || -f $dest ) ]] || { echo 'Unsafe install target' >&2; exit 1; }
  if ! cmp -s "$tmp/voxpolish" "$dest" || [[ ! -x $dest ]]; then
    if [[ -f $dest ]]; then
      backup=$(mktemp -d "$bin/voxpolish-backup.XXXXXXXX")
      cp -p -- "$dest" "$backup/voxpolish"
      echo "Previous binary: $backup/voxpolish"
    fi
    mv -T -- "$tmp/voxpolish" "$dest"
  fi
)
```

## Configure

From the checkout root, copy the defaults to the external directory for editing. This skips existing files:

```sh
dir="${XDG_CONFIG_HOME:-$HOME/.config}/voxpolish"
install -d -m 700 "$dir"
cp -n defaults/config.json defaults/prompt.md "$dir/"
```

Edit `$dir/config.json` for the model, temperature, timeout and OpenCC profiles, and `$dir/prompt.md` for editing instructions. Only use trusted configs: the endpoint receives the bearer token. HTTPS is required except on loopback.

### Create the API key file

For the default OpenRouter endpoint, create `~/.config/voxpolish/api-key` (or `$dir/api-key` if using a custom config directory). Store only the raw key, without quotes, a `Bearer` prefix, or a variable name. Keep the file private (`0600`) and out of Git. There is no embedded key.

Use a dedicated key with a spending limit. Run this in the same Bash session as the directory setup above. It prompts without echoing the key and refuses to overwrite an existing file:

```bash
read -rsp 'OpenRouter API key: ' key; echo
if [[ -n $key ]]; then
  (
    set -e
    umask 077
    tmp=$(mktemp "$dir/.key.XXXXXXXX")
    trap 'rm -f -- "$tmp"' EXIT
    printf '%s' "$key" > "$tmp"
    ln -T -- "$tmp" "$dir/api-key"  # Never overwrite an existing key.
  )
fi
unset key
```

`OPENROUTER_API_KEY` takes precedence if set in the calling process. A graphical user service may not inherit terminal exports. `--offline` skips credentials and networking. Without a key, on timeout (default 3 seconds), or on rejected responses, stdout contains the first conversion and stderr reports a fallback. A failed first conversion or configuration load preserves raw input. Fallback returns success so Voxtype can paste it. No retries.

## Enable in Voxtype

First test a non-sensitive sample without `--offline` (billable). Check stderr for fallback. Once enabled, all dictation using this post-processor goes to the configured endpoint when credentials are present.

```sh
printf '我们测试一下 OpenRouter API。\n' | ~/.local/bin/voxpolish
voxtype config set output.post_process.command "$HOME/.local/bin/voxpolish"
voxtype config set output.post_process.timeout_ms 5000
systemctl --user restart voxtype.service
```

Keep the Voxtype timeout longer than the API timeout. Each invocation rereads the config and prompt. To revert to the original local-only filter:

```sh
voxtype config set output.post_process.command '/usr/bin/opencc -c s2tw.json'
voxtype config set output.post_process.timeout_ms 30000
systemctl --user restart voxtype.service
```
