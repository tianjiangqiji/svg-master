package agent

// svgFramesHint 快速模式「多帧动画」的交付规范。
//
// 它走系统提示（与像素模式的 pixelGifStaticHint / pixelGifAnimHint 同一条路径），
// 不拼进用户输入框：输入框只放用户自己写的话，交付规范对用户隐形。
// 左栏选「静态」或「代码动画」时不注入本段，模型按静态图或 SMIL 动画交付。
const svgFramesHint = `
## 多帧交付规范（左栏已选「多帧动画」）
用户要的是可逐帧播放的多帧画面，不是单张静态图：
- 在根 <svg> 下用 <g data-frame="0">、<g data-frame="1">… 逐帧分组，帧号从 0 连续编号；
- 每帧都写完整内容，不要「同上」省略，也不要把帧拆成多个 <svg>；
- 各帧的画布尺寸与主体位置必须一致，只让需要动的部分变化，静止部分逐帧保持像素级一致以免闪烁；
- 帧数 6–16 帧起步，节奏与帧数按生成帧率换算。`

// svgFramesPrompt 返回快速模式「多帧动画」的附加系统提示。
func svgFramesPrompt() string { return svgFramesHint }
