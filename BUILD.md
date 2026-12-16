# BUILD.md — локальная сборка и установка picoclaw

Документация стенда, где собираются бинарники picoclaw для этого сервера.
(Верхний `README.md` — апстримный, от sipeed/picoclaw.)

## Откуда собиралось (актуальная установка, 12.12.2026)

| Параметр | Значение |
|---|---|
| Репозиторий | `/root/picoclaw` — форк `github.com/xxade/picoclaw` |
| Ветка | `feature/telegram-extended-formatting` |
| Коммит | `412b8477` — fix(skills): discover symlinked skill directories |
| Платформа | linux/arm64, Go 1.26.4 (`/usr/local/go/bin/go`) |
| Установлен в | `/usr/local/bin/picoclaw` (`/usr/bin/picoclaw` — симлинк туда) |
| Бэкап старого | `/usr/local/bin/backup-20261212/picoclaw` (сборка от 21.10.2026) |

Что за фикс в `412b8477`: `pkg/skills/loader.go` пропускал каталоги-симлинки
в `workspace/skills` (`os.ReadDir` → `DirEntry.IsDir()` для симлинка возвращает
`false`). Из-за этого picoclaw-агенты не видели скиллы-симлинки
(`kitchen-corp`/`kitchen-home` → `kitchen/skills/*`) и researchили исходники
вместо вызова обёртки. Теперь путь резолвится через `os.Stat`; тест —
`TestListSkillsSymlinkedSkillDir` в `pkg/skills/loader_test.go`.

## Сборка

⚠ `make build` НЕ работает на этом стенде: `go` не в PATH, а цель `generate`
виснет. Собирать напрямую (теги и ldflags — как в Makefile):

```bash
cd /root/picoclaw
COMMIT=$(git rev-parse --short=8 HEAD)
PATH=/usr/local/go/bin:$PATH CGO_ENABLED=0 go build \
  -tags goolm,stdjson \
  -ldflags "-X github.com/sipeed/picoclaw/pkg/config.Version=$COMMIT \
            -X github.com/sipeed/picoclaw/pkg/config.GitCommit=$COMMIT \
            -X github.com/sipeed/picoclaw/pkg/config.BuildTime=$(date +%FT%T%z) \
            -s -w" \
  -o build/picoclaw-new ./cmd/picoclaw
```

Тесты перед сборкой: `PATH=/usr/local/go/bin:$PATH go test ./pkg/skills/`
(первый прогон на ARM64 долгий — компилирует все зависимости).

## Установка

```bash
# бэкап текущего
mkdir -p /usr/local/bin/backup-$(date +%Y%m%d)
cp -a /usr/local/bin/picoclaw /usr/local/bin/backup-$(date +%Y%m%d)/picoclaw
# атомарная замена
cp build/picoclaw-new /usr/local/bin/picoclaw.new && mv /usr/local/bin/picoclaw.new /usr/local/bin/picoclaw
```

## Перезапуск сервисов (systemd)

- `picoclaw-rostics-gateway.service` — гейтвей Вопперят (конфиг
  `/root/.picoclaw-rostics/config.json`, workspace `/root/.picoclaw-rostics/workspace`).
  Перезапущен 12.12.2026 после установки фикса.
  `ExecStartPre` ждёт VPN-прокси (до 180 с). Health: `curl -s localhost:18791/health`.
- `picoclaw-gateway.service` — дефолтный гейтвей (`~/.picoclaw`). На 12.12.2026
  НЕ перезапущен — в памяти старый бинарник. Не срочно: в его workspace нет
  симлинков, фикс ему не нужен. Перезапустить — когда удобно.
- `picoclaw-rostics-launcher.service` / `picoclaw-launcher.service` — web UI.
  Отдельный бинарник `picoclaw-launcher`, собирается через `make build-launcher`
  (тянет web-фронтенд через pnpm — на этом стенде не проверялось, рабочему
  дереву не мешать: `web/frontend/pnpm-lock.yaml` грязный). На 12.12.2026 не
  пересобран — в web UI список скиллов может отставать от реального (косметика).

## Проверка после установки

```bash
picoclaw version        # Expected: коммит сборки (например, 412b8477)
PICOCLAW_CONFIG=/root/.picoclaw-rostics/config.json picoclaw skills list
#   → должны быть kitchen-corp и kitchen-home (workspace)
curl -s localhost:18791/health
systemctl is-active picoclaw-rostics-gateway
```

## История сборок

- **16.12.2026, `d44ca613`** — фикс workspace-guard: резолв симлинков самого
  cwd (`guardCommand`), иначе cwd = симлинкнутый каталог скилла блокировал
  все команды («path outside working dir») — ступор kitchen-агентов.
  Тест `TestShellTool_CwdSymlinkInsideWorkspaceAllowed`. Установлен,
  rostics-гейтвей перезапущен. Бэкап: `/usr/local/bin/backup-20261216/`.
- **12.12.2026, `412b8477`** — фикс симлинков в `pkg/skills/loader.go` + тест.
  Установлен в `/usr/local/bin/picoclaw`, rostics-гейтвей перезапущен.
- **21.10.2026 (предыдущая)** — сборка из дерева `ba09d58f` (telegram rich
  messages). Бэкап: `/usr/local/bin/backup-20261212/picoclaw`.