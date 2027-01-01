package hide

import (
	"strings"
	"testing"
)

// The secrets here are made up. Each has S3CR or a name in it, so the test can see
// if a part is left.
func TestSecretsAreHidden(t *testing.T) {
	for _, text := range []string{
		`password=S3CRet!`, `DB_PASSWORD: S3CRet`, `{"password":"S3CR et\"x"}`, `{\"db_password\":\"S3CRet\"}`, `password = 'S3CR et'`,
		`PGPASSWORD=S3CRet psql`, `mysql --password S3CRet -h db`, `login -token S3CRet`, `token=S3CRet&user=1`, `api_key: S3CRet`, `"apiKey" : "S3CRet"`,
		`clientSecret=S3CRet`, `AWS_SECRET_ACCESS_KEY=S3CR/abc+def`, `x-api-key: S3CRet`, `the password: "S3CRet`,
		`postgres://shop:S3CRet@db:5432/shop`, `redis://:S3CR@et/x@cache:6379`, `amqp://a:S3CR:et@mq`,
		`Authorization: Bearer S3CRet.abc-def`, `authorization=Basic S3CRet12==`, `got "Bearer S3CRet123"`,
		`Cookie: session=S3CRet; theme=dark`, `Set-Cookie: id=S3CRet; Path=/`,
		`key AKIAS3CRS3CRS3CRS3CR used`, `ghp_S3CRabcdefghijklmnopqrstuvwxyz0123`, `xoxb-1234-S3CRabcdef`, `sk-S3CRabcdefghijklmnop`, `sk_live_S3CRabcdefgh`,
		`jwt eyJhbGciOiJI.S3CRabc.S3CRdef end`, `glpat-S3CRabcdefghijklm`,
		`value aGVsbG8S3CRgd29ybGQgdGhpcyBpcyBh end`, `S3CRd29ybGQgdGhp/cyBpcyBhIHNlY3JldCBr+ZXkgdG8gaGlkZQ==`,
		"-----BEGIN RSA PRIVATE KEY-----\nS3CR\nS3CRx\n-----END RSA PRIVATE KEY-----", `"-----BEGIN PRIVATE KEY-----\nS3CR\n-----END PRIVATE KEY-----"`,
		`mail from S3CR.person@example.com`,
	} {
		got, n := Secrets(text)
		if strings.Contains(got, "S3CR") || strings.Contains(got, "et@") || n == 0 {
			t.Errorf("%s\nbecame %s (%d)", text, got, n)
		}
	}
}

func TestTheRestStays(t *testing.T) {
	for text, want := range map[string]string{
		`{"level":"error","password":"x y","user":"ann"}`:                      `{"level":"error","password":"[hidden]","user":"ann"}`,
		`postgres://shop:abc@db:5432/shop?sslmode=off`:                         `postgres://shop:[hidden]@db:5432/shop?sslmode=off`,
		`Authorization: Bearer abc123def`:                                      `Authorization: Bearer [hidden]`,
		`token=abc, user=7`:                                                    `token=[hidden], user=7`,
		"-----BEGIN PRIVATE KEY-----\na\n-----END PRIVATE KEY-----\nnext line": "[hidden]\n[hidden]\n[hidden]\nnext line",
	} {
		if got, _ := Secrets(text); got != want {
			t.Errorf("%s\n got %s\nwant %s", text, got, want)
		}
	}
	for _, text := range []string{
		`dial tcp 10.0.3.17:5432: connection refused`, `pod web-7f9c8d6b5-xk2zp was killed`, `tests passed: 12`, `the password is wrong`,
		`password authentication failed for user "shop"`, `basic settings were loaded`, `GET http://shop:8080/products/12 200`,
		`trace 1b4e28ba-2fa1-11d2-883f-b9a761bde3fb`, `image shop@sha256:9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08`,
		`java.lang.IllegalStateException at com.example.shop.internal.PaymentServiceFactoryBean`, `2027-01-01T12:00:00.123Z ok`,
		`/var/lib/kubelet/pods/volumes/kubernetes.io~empty-dir/cache`, ``,
	} {
		if got, n := Secrets(text); got != text || n != 0 {
			t.Errorf("%s\nbecame %s", text, got)
		}
	}
}

func TestAKeyWithoutAnEnd(t *testing.T) {
	got, _ := Secrets("-----BEGIN PRIVATE KEY-----\n" + strings.Repeat("S3CR\n", 50) + strings.Repeat("log line\n", 200))
	if strings.Contains(got, "S3CR") || !strings.Contains(got, "log line") {
		t.Errorf("got %s", got)
	}
}
