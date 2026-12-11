#!/usr/bin/env bash
set -euo pipefail

# Checks the project's own Markdown documentation: every relative link must
# name a file or directory of the repository, and every #anchor must name a
# heading (or an explicit id) of the linked Markdown file, with anchors
# computed as GitHub computes them. External links (http, https, mailto) are
# not fetched. Text in fenced code blocks and inline code is ignored.
# Checked: README.md, GLOSSARY.md and docs/.
#
# Usage: scripts/check-docs.sh [--help]
# Exit codes: 0 all links resolve, 1 a broken link or missing tool, 2 usage error.

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
readonly REPO_ROOT

usage() {
  sed -n '4,12p' "${BASH_SOURCE[0]}" | sed 's/^# \{0,1\}//'
}

# links FILE prints "line<TAB>target" for each inline link and image outside
# code.
links() {
  awk '
    /^[ \t]*(```|~~~)/ { fence = !fence; next }
    fence { next }
    {
      line = $0
      gsub(/`[^`]*`/, "", line)
      while (match(line, /\]\([^)[:space:]]+(\)|[[:space:]])/)) {
        target = substr(line, RSTART + 2, RLENGTH - 3)
        printf "%d\t%s\n", NR, target
        line = substr(line, RSTART + RLENGTH)
      }
    }
  ' "$1"
}

# anchors FILE prints the anchor of every heading of FILE as GitHub derives
# it (lower case; characters other than letters, digits, spaces, hyphens and
# underscores removed; spaces become hyphens; repeats get -1, -2, ...), and
# every explicit id or name attribute.
anchors() {
  LC_ALL=C awk '
    /^[ \t]*(```|~~~)/ { fence = !fence; next }
    fence { next }
    {
      rest = $0
      while (match(rest, /(id|name)="[^"]+"/)) {
        attr = substr(rest, RSTART, RLENGTH)
        sub(/^(id|name)="/, "", attr)
        sub(/"$/, "", attr)
        print attr
        rest = substr(rest, RSTART + RLENGTH)
      }
    }
    /^#+[ \t]/ {
      text = $0
      sub(/^#+[ \t]+/, "", text)
      sub(/[ \t]+#+[ \t]*$/, "", text)
      # A link in a heading contributes its text only.
      while (match(text, /\[[^]]*\]\([^)]*\)/)) {
        link = substr(text, RSTART, RLENGTH)
        sub(/^\[/, "", link)
        sub(/\]\(.*$/, "", link)
        text = substr(text, 1, RSTART - 1) link substr(text, RSTART + RLENGTH)
      }
      slug = tolower(text)
      gsub(/[^a-z0-9 _-]/, "", slug)
      gsub(/ /, "-", slug)
      if (slug in seen) {
        seen[slug]++
        print slug "-" seen[slug]
      } else {
        seen[slug] = 0
        print slug
      }
    }
  ' "$1"
}

main() {
  case "${1:-}" in
    "") ;;
    -h | --help)
      usage
      exit 0
      ;;
    *)
      echo "error: unknown argument: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
  command -v git >/dev/null 2>&1 || {
    echo "error: git is required" >&2
    exit 1
  }

  cd "$REPO_ROOT"
  local files=()
  mapfile -t files < <(git ls-files -- README.md GLOSSARY.md 'docs/*.md')
  if ((${#files[@]} == 0)); then
    echo "error: no Markdown files found" >&2
    exit 1
  fi

  local broken=0 checked=0 file line target path anchor dir resolved
  for file in "${files[@]}"; do
    dir="$(dirname "$file")"
    while IFS=$'\t' read -r line target; do
      case "$target" in
        http://* | https://* | mailto:*) continue ;;
      esac
      checked=$((checked + 1))
      path="${target%%#*}"
      anchor=""
      if [[ "$target" == *"#"* ]]; then
        anchor="${target#*#}"
      fi
      if [[ -z "$path" ]]; then
        resolved="$file"
      else
        resolved="$(realpath -m --relative-to=. "$dir/$path")"
      fi
      if [[ "$resolved" == ../* || ! -e "$resolved" ]]; then
        echo "$file:$line: broken link: $target (no such file in the repository)" >&2
        broken=$((broken + 1))
        continue
      fi
      if [[ -n "$anchor" && "$resolved" == *.md ]] && ! anchors "$resolved" | grep -qxF -- "$anchor"; then
        echo "$file:$line: broken link: $target (no heading #$anchor in $resolved)" >&2
        broken=$((broken + 1))
      fi
    done < <(links "$file")
  done

  if ((broken > 0)); then
    echo "error: $broken broken link(s) in ${#files[@]} files" >&2
    exit 1
  fi
  echo "All $checked relative links in ${#files[@]} Markdown files resolve."
}

main "$@"
