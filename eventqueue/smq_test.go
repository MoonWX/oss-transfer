package main

import (
	"encoding/base64"
	"encoding/xml"
	"strings"
	"testing"

	mns "github.com/aliyun/aliyun-mns-go-sdk"
	"github.com/valyala/fasthttp"
)

// Exercise the SDK's XML codec, signing and receipt URL escaping locally.
type smqTransport struct {
	t               *testing.T
	writes, settled int
}

func (lab *smqTransport) RoundTrip(_ *fasthttp.HostClient, req *fasthttp.Request, resp *fasthttp.Response) (bool, error) {
	if !strings.HasPrefix(string(req.Header.Peek("Authorization")), "MNS unit:") ||
		string(req.URI().Path()) != "/queues/transfer/messages" {
		lab.t.Error("invalid signed SMQ request")
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(hint))
	switch string(req.Header.Method()) {
	case "POST":
		var in mns.MessageSendRequest
		if xml.Unmarshal(req.Body(), &in) != nil || in.MessageBody != encoded {
			lab.t.Error("bad SMQ encoding")
		}
		lab.writes++
		resp.SetStatusCode(fasthttp.StatusCreated)
		resp.SetBodyString(`<Message><MessageId>one</MessageId></Message>`)
	case "GET":
		resp.SetStatusCode(fasthttp.StatusOK)
		resp.SetBodyString(`<Message><MessageId>one</MessageId><ReceiptHandle>r+100/=</ReceiptHandle><MessageBody>` + encoded + `</MessageBody></Message>`)
	case "DELETE":
		if string(req.URI().QueryArgs().Peek("ReceiptHandle")) != "r+100/=" {
			lab.t.Error("handle not preserved")
		}
		lab.settled++
		resp.SetStatusCode(fasthttp.StatusNoContent)
	default:
		lab.t.Fatal("unexpected operation")
	}
	return false, nil
}
func TestSMQSignedWireFormatAndDeletion(t *testing.T) {
	lab := &smqTransport{t: t}
	t.Setenv(mns.GlobalProxy, "")
	d := smqQueue("unit", func() mns.AliMNSQueue {
		c := mns.NewAliMNSClientWithConfig(mns.AliMNSClientConfig{EndPoint: "https://0.mns.cn-test.example.invalid", AccessKeyId: "unit", AccessKeySecret: "stub"})
		c.SetTransport(lab)
		return mns.NewMNSQueue("transfer", c)
	})
	p := newPublisher(d)
	defer p.close()
	if err := p.write(t.Context(), []byte(hint)); err != nil || lab.writes != 1 {
		t.Fatal(err)
	}
	exerciseReplay(t, d, hint, func() int { return lab.settled })
}
