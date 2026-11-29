package agent

// svgGifHint 快速模式的 GIF 交付规范。
//
// 它走系统提示（与像素模式的 pixelGifStaticHint / pixelGifAnimHint 同一条路径），
// 不再拼进用户输入框：输入框只放用户自己写的话，交付规范对用户隐形。
const svgGifHint = `
## 动图交付规范（GIF 动图开关已打开）
用户要的是可播放的动图，不是静态画面：
- 在根 <svg> 下用 <g data-frame="0">、<g data-frame="1">… 逐帧分组，帧号从 0 连续编号；
- 每帧都写完整内容，不要「同上」省略，也不要把帧拆成多个 <svg>；
- 各帧的画布尺寸与主体位置必须一致，只让需要动的部分变化，静止部分逐帧保持像素级一致以免闪烁；
- 帧数 6–16 帧起步，节奏按下面的生成帧率换算。`

// svgGifPrompt 返回快速模式的 GIF 附加系统提示。
func svgGifPrompt() string { return svgGifHint }
