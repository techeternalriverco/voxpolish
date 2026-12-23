# voxpolish

A one-shot Go filter for Voxtype. It reads a UTF-8 transcript from stdin, converts it with OpenCC `s2twp`, sends the result to an OpenAI-compatible Chat Completions endpoint, then applies `s2tw` before writing to stdout. It does not record audio or persist transcripts. The configured service receives the text and prompt, and may charge for requests. Review edited text before executing commands.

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

The binary embeds defaults. Copy them once for editable settings (do not overwrite existing customizations):

```sh
dir="${XDG_CONFIG_HOME:-$HOME/.config}/voxpolish"
install -d -m 700 "$dir"
cp -n config.json prompt.md "$dir/"
```

Set `model`, `temperature`, `timeout_ms` or the OpenCC profiles in `config.json`. `--config /path/to/config.json` uses that file and looks for `prompt.md` and `api-key` beside it. Only use trusted configs: the endpoint receives the bearer token. HTTPS is required except on loopback. The default is `openai/gpt-4o-mini` via OpenRouter.

For Voxtype, store a dedicated limited key outside the project. In Bash, in the same terminal as above:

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
