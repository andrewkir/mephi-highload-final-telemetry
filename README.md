# Аналитика потока телеметрии в Kubernetes

HTTP-сервис на Go принимает измерения CPU и RPS, прогнозирует интенсивность запросов и обнаруживает всплески и спады нагрузки. Все реплики приложения используют общее окно событий в Redis.

## Как работает сервис

NGINX Ingress направляет запрос через Kubernetes Service в одну из реплик. Обработчик передаёт измерение через канал рабочей goroutine. Redis в одной транзакции добавляет событие и возвращает окно для расчёта. Порядок событий определяется поступлением в Redis.

Прогноз следующего RPS равен среднему последних 50 значений. Пока окно заполняется, сервис усредняет доступные измерения. Начиная с 51-го события сервис сравнивает новое значение со средним **предыдущих** 50. Если отклонение по модулю превышает два стандартных отклонения, ответ содержит `rps_anomaly: true`.

Redis хранит 51 событие и кэш последнего результата на 10 минут. При чтении сервис сверяет идентификатор события в кэше с последней записью потока. Для кэша настроена политика `volatile-lru`. Redis использует временное хранилище, поэтому при пересоздании Pod история сбрасывается.

## Запуск в Minikube

Команды рассчитаны на Bash в Ubuntu. Для развёртывания установите Docker Engine, Minikube, kubectl и Helm 3. Пользователю нужен доступ к Docker. Для проверки API понадобятся curl и Python 3, для локальной сборки и тестов — Go 1.23 или новее.

Для виртуальной машины выделите 2 vCPU, 8 гб оперативной памяти и от 25 гб диска. В VMware это один виртуальный процессор с двумя ядрами. По умолчанию профиль Minikube получает 2 vCPU и 6 гб памяти. Количество vCPU задаётся переменной `MINIKUBE_CPUS`.

Из корня репозитория выполните:

```bash
bash scripts/deploy.sh
kubectl config use-context telemetry-lab
kubectl -n telemetry get deploy,pod,svc,ingress,hpa
```

Скрипт собирает образ `telemetry:vm` через Docker и загружает его в Minikube. В пространстве имён `telemetry` запускаются Redis и две реплики приложения. HPA масштабирует приложение до пяти реплик при целевой загрузке CPU 70% от запрошенных 50m на Pod. Компоненты мониторинга размещаются в пространстве имён `monitoring`.

Чтобы обращаться к API из Ubuntu, получите запись для `/etc/hosts`:

```bash
echo "$(minikube -p telemetry-lab ip) telemetry.test"
```

Добавьте выведенную строку в `/etc/hosts`. Если имя уже указано, обновите IP в существующей записи. Проверьте доступность:

```bash
export BASE=http://telemetry.test
curl -i "$BASE/readyz"
```

## HTTP API

| Метод | Путь | Назначение |
|---|---|---|
| POST | `/ingest` | Принимает время измерения в RFC 3339, загрузку CPU в процентах и RPS. Возвращает результат обработки. |
| GET | `/analyze` | Возвращает последнюю статистику. Параметр `cache=off` включает пересчёт по истории. |
| GET | `/metrics` | Возвращает метрики в формате Prometheus. |
| GET | `/healthz` | Проверяет доступность HTTP-сервера. |
| GET | `/readyz` | Проверяет готовность приложения принимать запросы с учётом доступности Redis. |

Отправьте измерение и прочитайте результат:

```bash
curl -fsS -H 'Content-Type: application/json' \
  -d "{\"timestamp\":\"$(date -u +%FT%TZ)\",\"cpu\":42,\"rps\":100}" \
  "$BASE/ingest" | python3 -m json.tool

curl -fsS "$BASE/analyze" | python3 -m json.tool
```

При первом измерении с RPS 100 ответ содержит `window_size: 1`, `forecast_next_rps: 100` и `baseline_ready: false`.

## Тестирование

Исходники и тесты находятся в [cmd/telemetry](cmd/telemetry/). Запустите модульные тесты из корня репозитория:

```bash
go test ./...
```

Для проверки развёрнутого API запустите сценарий точности отдельно от генераторов нагрузки:

```bash
python3 scripts/accuracy.py
```

Сценарий отправляет 50 прогревочных и 500 размеченных измерений. Он выводит долю прогнозов в пределах ±10% от следующего фактического значения, число обнаруженных и пропущенных всплесков и долю ложных срабатываний.

### Нагрузка и эффект кэша

Установите Vegeta и запустите сценарии последовательно:

```bash
go install github.com/tsenart/vegeta/v12@v12.12.0
export PATH="$PATH:$(go env GOPATH)/bin"

bash scripts/load.sh 500 5m
bash scripts/load.sh 1100 2m
bash scripts/cache.sh
```

Аргументы `load.sh` задают частоту POST-запросов в секунду и длительность прогона. Фактическую пропускную способность показывает поле `throughput` в выводе Vegeta. В `results/` для каждого прогона создаётся каталог с задержками и кодами ответов, журналом HPA, проверками готовности и рядами Prometheus по аномалиям и доступным репликам. Скрипт `cache.sh` сравнивает среднюю задержку чтения одного окна при включённом и выключенном кэше.

Для моделирования отдельных устройств используйте сценарий Locust. Каждое устройство отправляет до пяти измерений в секунду:

```bash
mkdir -p results
python3 -m venv .venv
.venv/bin/pip install 'locust>=2.31,<3'
.venv/bin/locust -f scripts/locustfile.py --headless -u 100 -r 100 -t 5m \
  --host http://telemetry.test --csv results/locust
```

## Мониторинг и профилирование

Выполните каждую команду проброса порта в отдельном терминале. Интерфейсы будут доступны на `localhost` внутри ВМ.

| Компонент | Команда | Адрес |
|---|---|---|
| Grafana | `kubectl -n monitoring port-forward svc/monitor-grafana 3000:80` | [localhost:3000](http://localhost:3000) |
| Prometheus | `kubectl -n monitoring port-forward svc/monitor-kube-prometheus-st-prometheus 9090:9090` | [localhost:9090](http://localhost:9090) |
| Alertmanager | `kubectl -n monitoring port-forward svc/monitor-kube-prometheus-st-alertmanager 9093:9093` | [localhost:9093](http://localhost:9093) |

В Grafana доступны дашборды «HTTP и масштабирование» и «Аномалии потока». Войдите под именем `admin`. Получите пароль из секрета Kubernetes:

```bash
kubectl -n monitoring get secret monitor-grafana -o jsonpath='{.data.admin-password}' | base64 -d
echo
```

В Prometheus откройте **Status → Target health** и найдите группу `serviceMonitor/telemetry/telemetry/0`. Правило `FrequentRPSAnomalies` отправляет оповещение в Alertmanager, когда оценка количества аномалий за минуту превышает пять.

Для сбора CPU-профиля одной реплики запустите `kubectl -n telemetry port-forward deploy/telemetry 6060:6060`. В другом терминале во время нагрузки выполните:

```bash
mkdir -p results
curl -fsS 'http://localhost:6060/debug/pprof/profile?seconds=20' -o results/cpu.pprof
go tool pprof -top results/cpu.pprof
```

## Остановка и повторный запуск

Чтобы приостановить кластер, выполните `minikube -p telemetry-lab stop`. Для продолжения работы запустите `minikube -p telemetry-lab start` и проверьте IP для `telemetry.test`.
