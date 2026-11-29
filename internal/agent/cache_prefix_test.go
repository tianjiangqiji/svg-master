package agent

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"svg-master/internal/llm"
)

// 左栏生成帧率变化时，system 与 tools 必须逐字节不变（四种协议的提示缓存都以它们开头），
// 帧率只允许出现在本轮用户消息末尾。
func TestPlaybackSettingChangesKeepSystemAndToolsStable(t *testing.T) {
	ctx := context.Background()
	newEngine := func(fps int) (*Engine, *recordingClient) {
		rec := &recordingClient{inner: &fakeClient{steps: []fakeStep{textStep("好的")}}}
		deps := testDeps(nil, nil)
		deps.Client = rec
		deps.Settings.MaxFPS = fps
		return New(deps), rec
	}
	first, firstRec := newEngine(8)
	if _, err := first.Run(ctx, Task{Prompt: "画一只猫", SVGForm: "frames"}); err != nil {
		t.Fatal(err)
	}
	second, secondRec := newEngine(14)
	if _, err := second.Run(ctx, Task{Prompt: "再画一只", SVGForm: "frames", History: first.History()}); err != nil {
		t.Fatal(err)
	}

	a, b := firstRec.requests[0], secondRec.requests[0]
	if a.System != b.System {
		t.Fatal("changing the playback slider rewrote the system prompt and broke the cache prefix")
	}
	if strings.Contains(a.System, "## 动画帧率") {
		t.Fatal("the playback note must not live in the system prompt")
	}
	if !reflect.DeepEqual(a.Tools, b.Tools) {
		t.Fatal("changing the playback slider rewrote the tool list")
	}
	for _, req := range []llm.Request{a, b} {
		last := req.Messages[len(req.Messages)-1]
		if !strings.Contains(last.Text(), "生成帧率：") {
			t.Fatalf("the playback note should be appended to the current user message, got %q", last.Text())
		}
	}
	if !strings.Contains(a.Messages[len(a.Messages)-1].Text(), "生成帧率：8 fps") ||
		!strings.Contains(b.Messages[len(b.Messages)-1].Text(), "生成帧率：14 fps") {
		t.Fatal("the playback note should follow the slider value")
	}
	// 历史 append-only：第二次请求的消息序列必须以第一次请求的完整序列为前缀。
	for i := range firstRec.requests[0].Messages {
		if !reflect.DeepEqual(firstRec.requests[0].Messages[i], b.Messages[i]) {
			t.Fatalf("message %d changed between turns", i)
		}
	}
}
// 代码动画与静态图都不该收到帧率提示：节奏由 SMIL 自己写，静态没有时间轴。
func TestPlaybackNoteOnlyForFrames(t *testing.T) {
	ctx := context.Background()
	for _, form := range []string{"code", "static"} {
		t.Run(form, func(t *testing.T) {
			rec := &recordingClient{inner: &fakeClient{steps: []fakeStep{textStep("好的")}}}
			deps := testDeps(nil, nil)
			deps.Client = rec
			deps.Settings.MaxFPS = 12
			if _, err := New(deps).Run(ctx, Task{Prompt: "画一只猫", SVGForm: form}); err != nil {
				t.Fatal(err)
			}
			req := rec.requests[0]
			if strings.Contains(req.System, "生成帧率") {
				t.Fatal("代码动画/静态图不应在系统提示里出现帧率")
			}
			for _, m := range req.Messages {
				if strings.Contains(m.Text(), "生成帧率：") {
					t.Fatalf("%s 形态不应收到帧率提示，实际：%q", form, m.Text())
				}
			}
		})
	}
}
