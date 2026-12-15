# Gonalysis

Gonalysis - небольшой сервис на Go. Для прогноза загрузки CPU и числа запросов
в секунду (RPS) он берет среднее за последние 50 измерений. Начиная с 51-го
измерения сервис отмечает аномалии, если значение отличается от среднего за
предыдущие 50 измерений больше чем на два стандартных отклонения.
У всех реплик общая история в Redis. Кэш действует 60 секунд или до новой записи.

## Быстрый запуск

Нужны Docker Compose и свободный порт 8080. Команды запускаем из корня проекта.

```sh
docker compose up --build -d --wait
curl -i http://localhost:8080/ready
curl -i http://localhost:8080/metrics \
  -H 'Content-Type: application/json' \
  -d '{"timestamp":1735689600,"cpu":45.7,"rps":850}'
curl -i http://localhost:8080/analyze
```

Остановка - `docker compose down --volumes`. При перезапуске Redis история пропадает.

## API

| Запрос          | Что делает                                                           |
|-----------------|----------------------------------------------------------------------|
| `POST /metrics` | Принимает время Unix в секундах, CPU (0-100%) и RPS (от 0).          |
| `GET /analyze`  | Отдает прогноз и признаки аномалий. До первой записи возвращает 204. |
| `GET /metrics`  | Отдает метрики одной реплики для Prometheus.                         |
| `GET /health`   | Проверяет, работает ли сам сервис.                                   |
| `GET /ready`    | Проверяет связь с Redis.                                             |

## Запуск в Minikube

На Linux нужны Docker, Minikube, kubectl и Helm. Кластеру выделяем 4 CPU и 6144 МБ.
NGINX принимает запросы на `/metrics` и `/analyze`. HPA поддерживает от 2 до 5
реплик при целевой загрузке CPU 70%.

```sh
minikube start -p gonalysis --driver=docker --cpus=4 --memory=6144 \
  --kubernetes-version=v1.37.0 --addons=metrics-server,ingress
kubectl --context gonalysis -n ingress-nginx rollout status deployment/ingress-nginx-controller
docker build -t gonalysis:local .
minikube -p gonalysis image load gonalysis:local
helm upgrade --install redis oci://registry-1.docker.io/bitnamicharts/redis \
  --version 28.3.20 --kube-context gonalysis -n gonalysis --create-namespace \
  -f k8s/redis-values.yaml --wait
kubectl --context gonalysis -n gonalysis apply -f k8s/app.yaml
kubectl --context gonalysis -n gonalysis rollout status deployment/gonalysis
kubectl --context gonalysis -n gonalysis get pods,ingress,hpa
curl -i "http://$(minikube -p gonalysis ip)/analyze"
```

После правок в Go заново собираем и загружаем образ, затем выполняем
`kubectl --context gonalysis -n gonalysis rollout restart deployment/gonalysis`.
Остановка кластера - `minikube stop -p gonalysis`.

## Мониторинг

```sh
helm upgrade --install prometheus prometheus \
  --repo https://prometheus-community.github.io/helm-charts --version 31.3.1 \
  --kube-context gonalysis -n monitoring --create-namespace \
  -f monitoring/prometheus.yaml --wait
kubectl --context gonalysis -n monitoring create configmap gonalysis-dashboards \
  --from-file=monitoring/dashboards/ --dry-run=client -o yaml | \
  kubectl --context gonalysis -n monitoring apply -f -
helm upgrade --install grafana grafana \
  --repo https://grafana-community.github.io/helm-charts --version 15.5.0 \
  --kube-context gonalysis -n monitoring -f monitoring/grafana.yaml --wait
```

Первая команда покажет пароль для `admin`, вторая откроет [Grafana](http://localhost:3000).
В **Dashboards > Gonalysis** видны нагрузка, задержки, аномалии, кэш и число реплик.

```sh
kubectl --context gonalysis -n monitoring get secret grafana \
  -o jsonpath='{.data.admin-password}' | base64 --decode && echo
kubectl --context gonalysis -n monitoring port-forward svc/grafana 3000:80
```

Prometheus опрашивает поды каждые 5 секунд. Если за минуту набралось больше 5
аномалий, в Alertmanager появится предупреждение. Команды запускаем в разных терминалах.

```sh
kubectl --context gonalysis -n monitoring port-forward svc/prometheus-server 9090:80
kubectl --context gonalysis -n monitoring port-forward svc/prometheus-alertmanager 9093:9093
```

## Тестирование

Для проверки точности останавливаем остальной трафик и выбираем одну команду.
Скрипт заменит историю измерений тестовыми данными.

```sh
python3 scripts/check_analytics.py                                  # Локально
python3 scripts/check_analytics.py "$(minikube -p gonalysis ip):80"  # Minikube
```

Для нагрузочных тестов ставим Locust (Python 3.11+) и выбираем один сценарий.

```sh
python3 -m venv .venv
.venv/bin/python -m pip install -r loadtest/requirements.txt

# Локально, цель 1000 RPS
.venv/bin/locust -f loadtest/locustfile.py -H http://localhost:8080 \
  --headless --reset-stats -u 100 -r 25 -t 34s --tags ingest

# Minikube, 5 минут на 500 RPS и еще минута на 1050 RPS
bash loadtest/run.sh
```

[Скрипт для Minikube](loadtest/run.sh) сохраняет результаты Locust, логи
масштабирования и проверки доступности в `loadtest/results/`.

- За 5 минут - 494.18 RPS, p95 8 мс, 3 тайм-аута. Число реплик выросло с 2 до 4.
- В отдельном тесте на пике - 1051.17 RPS, p95 15 мс, без ошибок.

## Сравнение работы с кэшем и без него

Останавливаем Compose. Запускаем Redis и две копии сервиса (Go 1.22+).
Для каждой команды нужен отдельный терминал.

```sh
redis-server redis.conf --port 6380
REDIS_ADDR=127.0.0.1:6380 HTTP_ADDR=127.0.0.1:8080 go run .
REDIS_ADDR=127.0.0.1:6380 HTTP_ADDR=127.0.0.1:8081 CACHE_ENABLED=false go run .
```

В четвертом терминале сравниваем время чтения. Во время замера ничего не записываем.

```sh
python3 scripts/check_analytics.py
python3 scripts/compare_cache.py
```

Для профилирования CPU и памяти запускаем одну копию сервиса с `PPROF_ENABLED=true`
и открываем [pprof](http://127.0.0.1:6060/debug/pprof/).
