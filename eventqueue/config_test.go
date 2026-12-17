package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func exampleSecrets(t *testing.T) {
	t.Helper()
	for _, name := range []string{"QUEUE_PASSWORD", "QUEUE_TOKEN", "ROCKETMQ_ACCESS_KEY", "ROCKETMQ_SECRET_KEY", "ALIBABA_CLOUD_ACCESS_KEY_ID", "ALIBABA_CLOUD_ACCESS_KEY_SECRET"} {
		t.Setenv(name, "not-a-real-credential")
	}
	t.Setenv("SOURCE_TOKEN", ingressSecret)
	t.Setenv("TASK_TOKEN", masterSecret)
	t.Setenv("SERVICE_BUS_CONNECTION_STRING", "Endpoint=sb://unit.servicebus.windows.net/;SharedAccessKeyName=unit;SharedAccessKey=ZXhhbXBsZQ==")
}
func TestExamplesCoverAllDrivers(t *testing.T) {
	exampleSecrets(t)
	files, err := filepath.Glob("examples/*.json")
	if err != nil || len(files) != len(drivers) {
		t.Fatal(err, len(files), len(drivers))
	}
	seen := map[string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		s, err := configure(b)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		name := strings.TrimSuffix(filepath.Base(f), ".json")
		if name != s.driver.name || s.driver.consume == nil || s.driver.publish == nil || s.driver.identity == "" {
			t.Fatalf("invalid driver %s", f)
		}
		if s.cfg.Ingress != nil && s.producer.writer != nil {
			t.Error("configuration opened a connection")
		}
		seen[name] = true
	}
	for name := range drivers {
		if !seen[name] {
			t.Errorf("missing example for %s", name)
		}
	}
}
func TestInvalidQueueSettingsFailClosed(t *testing.T) {
	exampleSecrets(t)
	for _, raw := range []string{
		`{}`,
		`{"type":"invalid"}`,
		`{"type":"kafka","brokers":["mq:9092"],"topic":"a","group":"g","plaintext":true}`,
		`{"type":"kafka","brokers":["mq:99999"],"topic":"a","group":"g"}`,
		`{"type":"kafka","brokers":["mq:9093"],"topic":"a","group":"g","sessionTimeoutSeconds":1}`,
		`{"type":"kafka","brokers":["mq:9093"],"topic":"a","group":"g","sasl":"plain"}`,
		`{"type":"redis","url":"redis://mq:6379","stream":"s","group":"g","consumer":"c"}`,
		`{"type":"redis","url":"rediss://mq:6379","stream":"s","group":"g","consumer":"c","password":"never-print"}`,
		`{"type":"redis","url":"rediss://mq:6379","stream":"s","Stream":"c","group":"g","consumer":"c"}`,
		`{"type":"redis","url":"rediss://mq:6379","stream":"s","group":"g"}`,
		`{"type":"rabbitmq","url":"amqps://guest:never-print@mq","queue":"q","username":"x","passwordEnv":"QUEUE_PASSWORD"}`,
		`{"type":"rabbitmq","url":"amqps://mq","queue":"q","queueType":"transient","username":"x","passwordEnv":"QUEUE_PASSWORD"}`,
		`{"type":"jetstream","url":"tls://mq:4222","stream":"s","subject":"wild.*","durable":"d"}`,
		`{"type":"pulsar","url":"pulsar+ssl://mq:6651","topic":"non-persistent://t/n/d","subscription":"s"}`,
		`{"type":"pulsar","url":"pulsar+ssl://mq:6651","topic":"persistent://t//d","subscription":"s"}`,
		`{"type":"rocketmq","endpoint":"mq:8081","topic":"t","group":"g","secretKeyEnv":"ROCKETMQ_SECRET_KEY"}`,
		`{"type":"sqs","region":"us-east-1","url":"https://sqs.us-east-1.amazonaws.com/000000000000/task.fifo"}`,
		`{"type":"smq","endpoint":"https://example.com","queue":"test"}`,
		`{"type":"pubsub","project":"a","topic":"projects/b/topics/t","subscription":"s"}`,
		`{"type":"servicebus","queue":"a","connectionEnv":"QUEUE_PASSWORD"}`,
	} {
		_, err := openDriver(json.RawMessage(raw), true, true)
		if err == nil || strings.Contains(err.Error(), "never-print") {
			t.Errorf("invalid queue accepted or leaked settings: %s", raw)
		}
	}
}
func TestConfigBindsOnlyOneSourceAndOneDestination(t *testing.T) {
	exampleSecrets(t)
	const q = `{"type":"redis","url":"redis://127.0.0.1:6379","stream":"events","group":"master","consumer":"relay"}`
	const source = `"ingress":{"listen":"127.0.0.1:8081","provider":"aws","tokenEnv":"SOURCE_TOKEN"}`
	const target = `"delivery":{"url":"https://master.example.com/api/hooks/webhook/123","tokenEnv":"TASK_TOKEN"}`
	const begin = `{"bucket":"photos","queue":` + q + `,`
	const both = begin + source + "," + target + "}"
	bad := []string{
		both + "{}",
		strings.Replace(both, `"bucket":`, `"bucket":"other","Bucket":`, 1),
		strings.Replace(both, "127.0.0.1:8081", "0.0.0.0:8081", 1),
		strings.Replace(both, "127.0.0.1:8081", "127.0.0.1:0", 1),
		strings.Replace(both, "SOURCE_TOKEN", "TASK_TOKEN", 1),
		strings.Replace(both, "SOURCE_TOKEN", "never-print!", 1),
		strings.Replace(both, "https:", "http:", 1),
		strings.Replace(both, "master.example.com", "user:never-print@master.example.com", 1),
		strings.Replace(both, "master.example.com", "master.example.com:99999", 1),
		strings.Replace(both, "123", "123?secret=never-print", 1),
		strings.Replace(both, "/webhook/", "/jdcloud/", 1),
		strings.Replace(both, "/webhook/", "/../webhook/", 1),
		strings.Replace(both, "/webhook/", "/%77ebhook/", 1),
		strings.Replace(both, "aws", "jdcloud", 1),
		strings.Replace(both, `"TASK_TOKEN"`, `"TASK_TOKEN","format":"aws"`, 1),
		begin + source + `,"quarantine":` + q + `}`,
		begin + target + `,"quarantine":` + q + `}`,
		begin + target + `,"quarantine":` + strings.Replace(q, `"relay"`, `"other"`, 1) + `}`,
		strings.Repeat(" ", 65536) + both,
	}
	for i, b := range bad {
		if _, err := configure([]byte(b)); err == nil || strings.Contains(err.Error(), "never-print") {
			t.Errorf("accepted or leaked invalid configuration %d", i)
		}
	}
	for _, b := range []string{
		both, begin + source + "}", begin + target + "}",
		strings.Replace(both, "123", "r"+strings.Repeat("a", 32), 1),
		begin + target + `,"quarantine":` + strings.Replace(q, `"events"`, `"quarantine"`, 1) + `}`,
	} {
		if _, err := configure([]byte(b)); err != nil {
			t.Error(err)
		}
	}
}
