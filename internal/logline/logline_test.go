package logline

import "testing"

func TestParse(t *testing.T) {
	for name, tt := range map[string]struct {
		text string
		want Line
	}{
		"json":            {`{"level":"info","ts":"2026-12-29T15:46:46Z","msg":"order paid","id":7,"user":{"a":1},"none":null}`, Line{Info, "order paid", `id=7 user={"a":1}`}},
		"json in json":    {`{"level":"info","msg":"record","record":{"log_time":"x","error_severity":"ERROR","message":"relation \"a\" does not exist","user_name":"app"}}`, Line{Error, `relation "a" does not exist`, "user_name=app"}},
		"level as number": {`{"level":50,"time":1,"msg":"boom"}`, Line{Error, "boom", ""}},
		"no message":      {`{"status":200,"path":"/a"}`, Line{Unknown, "", "status=200 path=/a"}},
		"broken json":     {`{"level":"warn","msg":"cut o`, Line{Warn, `{"level":"warn","msg":"cut o`, ""}},
		"control codes":   {`{"msg":"a\u001b[31mb\nc"}`, Line{Unknown, "a[31mb c", ""}},
		"loguru":          {`2026-12-29 15:49:17.442 | DEBUG    | __main__:register:142 - gateway ok`, Line{Debug, "__main__:register:142 - gateway ok", ""}},
		"logfmt":          {`time="2026-12-25T13:40:31Z" level=debug msg="it \"works\"" user=5`, Line{Debug, `it "works"`, "user=5"}},
		"uvicorn":         {`INFO:     192.0.2.1:44686 - "GET /health HTTP/1.1" 200 OK`, Line{Info, `192.0.2.1:44686 - "GET /health HTTP/1.1" 200 OK`, ""}},
		"tracing":         {`2026-12-28T07:06:06.200088Z  WARN shop::data: item dropped dev=1`, Line{Warn, "shop::data: item dropped dev=1", ""}},
		"google":          {`E1229 15:19:47.908728  145466 v2.go:105] copy failed`, Line{Error, "v2.go:105] copy failed", ""}},
		"redis":           {`1:M 13 Oct 2026 11:53:25.414 # WARNING: no login`, Line{Warn, "no login", ""}},
		"postgres":        {`2026-12-29 15:46:46.603 UTC [28] ERROR:  deadlock detected`, Line{Error, "[28] ERROR:  deadlock detected", ""}},
		"plain":           {`Rollout restart requested`, Line{Unknown, "Rollout restart requested", ""}},
		"plain but bad":   {`java.lang.Exception: no memory`, Line{Error, "java.lang.Exception: no memory", ""}},
		"only a time":     {`2026-12-29 15:46:46`, Line{Unknown, "2026-12-29 15:46:46", ""}},
		"empty":           {``, Line{}},
	} {
		if got := Parse(tt.text); got != tt.want {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, tt.want)
		}
	}
}

func TestLevelIsNotFooledByOrdinaryWords(t *testing.T) {
	for _, text := range []string{"0 errors found", "retry after error handling", `{"level":"info","msg":"saw an ERROR: x"}`} {
		if LevelOf(text) >= Warn {
			t.Errorf("%q is not a problem", text)
		}
	}
}

func BenchmarkLevelOf(b *testing.B) {
	text := `{"level":"info","ts":"2026-12-29T15:46:46.652651703Z","logger":"postgres","msg":"record","record":{"message":"checkpoint complete: wrote 118 buffers"}}`
	for b.Loop() {
		LevelOf(text)
	}
}
