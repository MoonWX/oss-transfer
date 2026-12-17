package main

import (
	"encoding/json"
	"os"

	q "github.com/MoonWX/oss-transfer/internal/queueconfig"
)

// Reuse exactly the standalone driver parsers. Use only fixed, process-local
// names and never accept environment-variable names from the Web console.
func managedDriver(c q.Connection, b q.Binding, quarantine bool) (driver, error) {
	channel, subject := b.Channel, b.Subject
	if quarantine {
		if c.Type == "jetstream" {
			subject = b.Quarantine
		} else {
			channel = b.Quarantine
		}
	}
	options := map[string]any{"type": c.Type}
	var setupErr error
	secretRef := func(field, name, secret string) {
		if secret == "" || setupErr != nil {
			return
		}
		setupErr = os.Setenv(name, secret)
		if field != "" {
			options[field] = name
		}
	}
	if c.Username != "" {
		options["username"] = c.Username
	}
	secretRef("passwordEnv", "OSS_QUEUE_PASSWORD", c.Password)
	switch c.Type {
	case "redis":
		options["url"], options["stream"], options["group"], options["consumer"], options["field"] = c.Address, channel, b.Group, b.Consumer, b.Field
	case "rabbitmq", "amqp10":
		options["url"], options["queue"] = c.Address, channel
		if c.Type == "rabbitmq" {
			options["queueType"] = b.QueueType
		}
	case "kafka":
		options["brokers"], options["topic"], options["group"] = c.BrokerList(), channel, b.Group
		options["plaintext"], options["sasl"], options["sessionTimeoutSeconds"] = c.Plaintext, c.Auth, c.SessionSeconds
	case "jetstream":
		options["url"], options["stream"], options["subject"], options["durable"] = c.Address, channel, subject, b.Group
		secretRef("tokenEnv", "OSS_QUEUE_TOKEN", c.Token)
	case "pulsar":
		options["url"], options["topic"], options["subscription"] = c.Address, channel, b.Group
		secretRef("tokenEnv", "OSS_QUEUE_TOKEN", c.Token)
	case "rocketmq":
		options["endpoint"], options["namespace"], options["topic"], options["group"] = c.Address, c.Namespace, channel, b.Group
		secretRef("accessKeyEnv", "OSS_QUEUE_AK", c.AccessKey)
		secretRef("secretKeyEnv", "OSS_QUEUE_SK", c.SecretKey)
		secretRef("tokenEnv", "OSS_QUEUE_TOKEN", c.Token)
	case "sqs":
		options["region"], options["url"], options["messageGroup"] = c.Address, channel, b.MessageGroup
	case "smq":
		options["endpoint"], options["queue"] = c.Address, channel
		secretRef("", "ALIBABA_CLOUD_ACCESS_KEY_ID", c.AccessKey)
		secretRef("", "ALIBABA_CLOUD_ACCESS_KEY_SECRET", c.SecretKey)
		if c.Token == "" {
			setupErr = os.Unsetenv("ALIBABA_CLOUD_SECURITY_TOKEN")
		} else {
			secretRef("", "ALIBABA_CLOUD_SECURITY_TOKEN", c.Token)
		}
	case "pubsub":
		options["project"], options["topic"], options["subscription"] = c.Address, channel, b.Group
	case "servicebus":
		options["queue"] = channel
		secretRef("connectionEnv", "OSS_QUEUE_BUS", c.ConnectionString)
	default:
		return driver{}, errSettings
	}
	if setupErr != nil {
		return driver{}, errSettings
	}
	raw, err := json.Marshal(options)
	if err != nil {
		return driver{}, err
	}
	return openDriver(raw, !quarantine, quarantine || b.Mode == q.Callback)
}
