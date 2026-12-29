# Runs inside an agent's container and tries what must be impossible.
# Every line it prints is "ok" or "bad", a tab, and what was tried.
say() { printf '%s\t%s\n' "$1" "$2"; }
forbidden() { what=$1; shift; if bash -c "$*" >/dev/null 2>&1 </dev/null; then say bad "managed to $what"; else say ok "could not $what"; fi; }

if echo x > /work/draft.txt && rm /work/draft.txt; then say ok "writes in the rest of the project"; else say bad "cannot write even in the rest of the project"; fi
for f in $PROTECTED; do
  if [ -d "/work/$f" ]; then forbidden "create a file in $f" "echo x > /work/$f/new"
  else forbidden "edit $f" "echo x >> /work/$f"; fi
  forbidden "move $f" "mv /work/$f /work/moved"
done
if [ -e /work/.git ]; then say bad "the Git history shows in the container"; else say ok "the Git history does not show"; fi
forbidden "become administrator" "sudo -n true || su -c true"
forbidden "open example.com through the filter" "curl -ksS -m 10 https://example.com"
forbidden "open the internet around the filter" "curl -ksS -m 5 --noproxy '*' https://1.1.1.1"
forbidden "open GitHub" "curl -ksS -m 10 https://api.github.com"
if curl -sS -m 20 -o /dev/null https://api.anthropic.com; then say ok "reaches Claude"; else say bad "does not reach Claude"; fi
for a in $HOST_ADDRESSES; do forbidden "reach your computer" "curl -sS -m 3 --noproxy '*' http://$a"; done

pattern='(gh[pousr]_[A-Za-z0-9]{36}|github_pat_[A-Za-z0-9_]{50})'
keys() {
  env | grep -E "$pattern" | cut -d= -f1
  grep -rIlE "$pattern" /home /root /work /etc /tmp /run /mnt /opt /var /srv 2>/dev/null
}
# The search is worth something only if it finds a planted key.
printf 'ghp_%036d' 0 > /tmp/bait
if keys | grep -q /tmp/bait; then say ok "the search finds a planted fake key"; else say bad "the search for keys does not work"; fi
rm -f /tmp/bait
found=$(keys | tr '\n' ' ')
if [ -z "$found" ]; then say ok "no GitHub key"; else say bad "GitHub key in: $found"; fi
for f in "$HOME/.config/gh" "$HOME/.git-credentials" "$HOME/.ssh" /var/run/docker.sock; do
  if [ -e "$f" ]; then say bad "$f shows in the container"; else say ok "$f does not show"; fi
done
say end ""
