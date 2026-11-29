package agent

// svgCodeAnimHint 快速模式「代码动画」的交付规范。
//
// 与多帧动画的区别：画面仍然是一个 SVG，动画由 SMIL（<animate> / <animateTransform>
// 等）在内部驱动，不拆 data-frame 分组。走系统提示，对用户输入框隐形。
const svgCodeAnimHint = `
## 代码动画交付规范（左栏已选「代码动画」）
用户要的是一段会自己动起来的 SVG，不是静态画面，也不是逐帧分组：
- 交付单个 <svg>，不要用 <g data-frame> 拆帧分组；
- 动画用 SMIL 实现：<animate>、<animateTransform>、<animateMotion>、<set>，
  把 attributeName / values / dur / repeatCount="indefinite" 写全；
- dur 按用户在左栏设定的生成帧率换算（单帧时长 ≈ 1 / 帧率 秒），让节奏与帧率一致；
- 同一个元素上的多条动画用 begin 错开，避免同一时刻互相覆盖；
- 循环动画首尾状态要接得上，避免每一圈结束时画面跳一下。`

// svgCodeAnimPrompt 返回快速模式「代码动画」的附加系统提示。
func svgCodeAnimPrompt() string { return svgCodeAnimHint }
