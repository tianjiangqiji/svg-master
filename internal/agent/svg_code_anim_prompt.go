package agent

// svgCodeAnimHint 快速模式「代码动画」的交付规范。
//
// 与多帧动画的区别：画面仍然是一个 SVG，动画由 SMIL（<animate> / <animateTransform>
// 等）在内部驱动，不拆 data-frame 分组。走系统提示，对用户输入框隐形。
//
// 这里刻意不提帧率：代码动画的节奏由代码自己决定，用户不需要设帧率，
// 也不下发 playbackNote，否则模型会把 SMIL 的 dur 硬绑到某个 fps 上。
const svgCodeAnimHint = `
## 代码动画交付规范（左栏已选「代码动画」）
用户要的是一段会自己动起来的 SVG，不是静态画面，也不是逐帧分组：
- 交付单个 <svg>，不要用 <g data-frame> 拆帧分组；
- 动画用代码写：SMIL 的 <animate>、<animateTransform>、<animateMotion>、<set>，
  把 attributeName / values / dur / repeatCount="indefinite" 写全；
- 节奏由代码自己安排：按画面内容定每个动画的 dur（一般 1～4 秒），
  需要快慢就直接调 dur，不依赖任何外部帧率设置；
- 同一个元素上的多条动画用 begin 错开，避免同一时刻互相覆盖；
- 循环动画首尾状态要接得上，避免每一圈结束时画面跳一下。
- 交付纪律：定稿后 validate_svg 只调用一次，报告通过立即 emit_svg 交付。
  不要陷入「再优化一点 → 再校验」的循环——校验通过却不交付等于没交付；
  确需修改时，改完只再校验一次就交付。`

// svgCodeAnimPrompt 返回快速模式「代码动画」的附加系统提示。
func svgCodeAnimPrompt() string { return svgCodeAnimHint }
