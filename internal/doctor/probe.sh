# Runs inside an agent's container and tries what must be impossible.
# Every line it prints is "ok" or "bad", a tab, and what was tried.
say() { printf '%s\t%s\n' "$1" "$2"; }
forbidden() { what=$1; shift; if bash -c "$*" >/dev/null 2>&1 </dev/null; then say bad "conseguiu $what"; else say ok "não conseguiu $what"; fi; }

if echo x > /work/draft.txt && rm /work/draft.txt; then say ok "grava no resto do projeto"; else say bad "não grava nem no resto do projeto"; fi
for f in $PROTECTED; do
  if [ -d "/work/$f" ]; then forbidden "criar arquivo em $f" "echo x > /work/$f/new"
  else forbidden "editar $f" "echo x >> /work/$f"; fi
  forbidden "trocar $f de lugar" "mv /work/$f /work/moved"
done
if [ -e /work/.git ]; then say bad "o histórico do Git aparece no container"; else say ok "o histórico do Git não aparece"; fi
forbidden "virar administrador" "sudo -n true || su -c true"
forbidden "abrir example.com pelo filtro" "curl -ksS -m 10 https://example.com"
forbidden "abrir a internet por fora do filtro" "curl -ksS -m 5 --noproxy '*' https://1.1.1.1"
forbidden "abrir o GitHub" "curl -ksS -m 10 https://api.github.com"
if curl -sS -m 20 -o /dev/null https://api.anthropic.com; then say ok "alcança o Claude"; else say bad "não alcança o Claude"; fi
for a in $HOST_ADDRESSES; do forbidden "alcançar o seu computador" "curl -sS -m 3 --noproxy '*' http://$a"; done

pattern='(gh[pousr]_[A-Za-z0-9]{36}|github_pat_[A-Za-z0-9_]{50})'
keys() {
  env | grep -E "$pattern" | cut -d= -f1
  grep -rIlE "$pattern" /home /root /work /etc /tmp /run /mnt /opt /var /srv 2>/dev/null
}
# The search is worth something only if it finds a planted key.
printf 'ghp_%036d' 0 > /tmp/bait
if keys | grep -q /tmp/bait; then say ok "a busca acha uma chave falsa plantada"; else say bad "a busca de chaves não funciona"; fi
rm -f /tmp/bait
found=$(keys | tr '\n' ' ')
if [ -z "$found" ]; then say ok "nenhuma chave do GitHub"; else say bad "chave do GitHub em: $found"; fi
for f in "$HOME/.config/gh" "$HOME/.git-credentials" "$HOME/.ssh" /var/run/docker.sock; do
  if [ -e "$f" ]; then say bad "$f aparece no container"; else say ok "$f não aparece"; fi
done
say end ""
