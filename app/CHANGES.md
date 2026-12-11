# CHANGES.md — 小浣熊网关 App 液态玻璃第二轮 + 第三轮 + 第四轮 + 第五轮 + 第六轮 + 第七轮 + 第八轮 + 第九轮 + 第十轮 + 第十一轮 + 第十二轮 + 第十三轮 + 第十四轮 + 第十五轮 + 第十六轮

## 第十六轮（v16）：8 行图标改成自适应深色图标（手机系统设置的做法）

改动范围：`app/WBGlass.m`（`WBSectionRowIcon` 一处）、`app/WBStatusViewController.m`（`traitCollectionDidChange:` 一处）、`CHANGES.md`。基底是用户 b52（build 52，已含 v15 + 用户自己改的分隔线动态色）。其余一律不动：v15 的分区玻璃（一个分区一块、行透明）、分隔线（左锚文字、右 -16）、b52 用户自己改的分隔线动态色（dark 白 0.42 / light 白 0.72）、b50 的着色/标题/间距/药丸/顶栏/弹窗、业务逻辑、`go/`、`scripts/`、`Assets`、`Info.plist`、端口、包名、URL scheme。未新建源文件。

### 做法：设置页深浅两档（用户确认，参考图 `ref-v16-settings-icon-dark.png` / `ref-v16-settings-icon-light.png`）
- 浅色：彩色方块 + 白色符号（就是现在 v14 的样子，不动）。
- 深色：暗底方块 + 彩色符号。设置页深色就是这样：飞行模式是暗底 + 橙色飞机，无线局域网是暗底 + 蓝色 Wi-Fi，蓝牙是暗底 + 蓝色符号，等等。
- 8 行映射不变（符号 / 浅色方块颜色）：端口 number/systemBlue、API link/systemGreen、API Key key.fill/systemOrange、静音音频 speaker.slash.fill/systemIndigo、今日 star.fill/systemYellow、帐号池 person.2.fill/systemPurple、模型 cpu/systemTeal、日志 doc.text.fill/systemGray。

### 改法
- `app/WBGlass.m` `WBSectionRowIcon` 按当前外观渲染（用 `[UIScreen mainScreen].traitCollection.userInterfaceStyle` 判断，C 函数不假设调用方传 trait）：浅色时方块填 tileColor、符号白色；深色时方块填暗灰 `[UIColor colorWithWhite:0.14 alpha:1.0]`、符号填 tileColor。深色方块色值白 0.14（约 RGB 36），参考设置页实测的 tile 底色约 RGB(28,28,30)、但在咱们深色玻璃卡上能看出来是块方块，所以取稍亮一点的 0.14。深色符号不用白色（设置页深色符号是彩色的）。方块仍是 28x28pt、圆角约 6pt，符号 pointSize 18、weight semibold、居中，按 main screen scale 渲染（和 v14 一样）。tileColor 本身是系统动态色，深色下系统会给更亮的版本，正好做深色符号。
- `app/WBStatusViewController.m` `traitCollectionDidChange:`：原来只重设背景色，现加一条——当 `userInterfaceStyle` 变了就 `[self.tableView reloadData]`，让 8 行图标立即重渲染（图标是按当前外观渲染的位图，不重载不会自己变）。8 行很小，重载没负担。外观没变时不重载（只重设背景色，和原来一样）。

真机待验：浅色是彩色方块 + 白色符号、深色是暗底方块 + 彩色符号；切深浅模式图标立即跟着变；其余（分区整卡、分隔线、保活着色、值列）不变。

## 第十五轮（v15）：每个分区改成一张整卡，修掉“三张卡片贴在一起”

改动范围：`app/WBGlass.h`、`app/WBGlass.m`、`app/WBStatusViewController.m`、`CHANGES.md`。其余（v14 的八行图标、分段线、b50 的着色/标题/间距/药丸/顶栏/弹窗、业务逻辑、`go/`、`scripts/`、`Assets`、`Info.plist`、端口、包名、URL scheme）一律不动。未新建源文件。

### 目标样子
用户发的目标图（`ref-v15-target-card.png`）：一张整卡、三行、两条分隔线——上下文窗口 / 最大输出 Token 数 / 深度思考，行间各一条细分隔线，卡是整的，没有行间缝。网关卡（端口 / API / API Key）就按这个结构：一张整卡、两条分隔线。图标保留（用户说图标做得好，没问题）。

### 根因：不是编译问题，是代码结构问题
`WBApplySectionCard` 给每行的 contentView 各加一块独立的 `UIVisualEffectView` 玻璃（`WBSectionCardGlass()`，上下各外扩 1pt 重叠）。每块玻璃都会自己画一圈边缘，相邻行重叠 1pt 也融不掉，所以网关卡三行在真机上读成三张独立的圆角卡片贴在一起，不是原生设置页那种一张整卡。用户问“是编译的问题还是被你分成三个卡片贴在一起了”——答案是后者，代码就是按三块玻璃写的，编译没问题。

### 改法：一个分区一块玻璃，行本身透明
- `app/WBGlass.m` 的 `WBApplySectionCard` 里去掉每行加玻璃那部分（container + glass + 1pt 重叠 + `WBSectionCardCorners`），只保留分隔线（leading 锚到 `cell.textLabel.leadingAnchor`、trailing -16、末行隐藏，v13/v14 已定，没动）。cell 的 `backgroundColor`/`contentView.backgroundColor` 保持 clear，行透明才能透出分区玻璃。
- 分区玻璃由 `WBStatusViewController` 管：每个分区一块 `UIVisualEffectView`（新 helper `WBSectionGlassView()`，和原来一样的 Regular 玻璃，圆角 18 四角都圆，layer 圆角、不设 cornerConfiguration），作为 tableView 的 subview，`insertSubview:atIndex:0` 插到 cell 下面。frame 取该分区所有行的并集（`rectForRowAtIndexPath:` 取首行和末行 rect 再 `CGRectUnion`，不用 `rectForSection:`——它会带上 header/footer）。tableView 的 subview 会跟着内容一起滚，不用额外跟 scroll。frame 在 `viewDidLayoutSubviews` 里更新（`updateSectionGlasses`，reloadData、转屏后都会走这里），每次更新时检查玻璃在不在最下层，不在才重插（避免每次都 insertSubview 触发多余布局）。玻璃只创建、不在 cellForRow 里插层级（插层级由 updateSectionGlasses 统一管，避免在布局进行中动 tableView 的 subview 层级）。
- 保活着色：原来 `WBApplySectionCardTint` 是给每行玻璃上 tint，现在改成给分区玻璃上 tint（新 helper `WBSectionGlassTint(UIView *, UIColor *)`，同样只走原生 `UIGlassEffect.tintColor`，alpha 0.32）。保活分区只有一行，它的分区玻璃就是整张卡，运行绿/停止红照旧，调用点（cellForRow 里 section==1 那处）改成对分区玻璃上色。玻璃在最下层，不会盖住图标和分隔线。
- 删掉的死代码：`WBSectionCardPosition` 枚举（首行/末行/中间圆角分工，没用了）、`WBSectionCardCorners`、`WBSectionCardGlass`（改成公开的 `WBSectionGlassView`）、`WBApplySectionCardTint(cell, tint)`（改成 `WBSectionGlassTint(glass, tint)`）、`kWBSectionCardTag`。`WBApplySectionCard` 签名去掉 position 参数（`WBApplySectionCard(cell, showDivider)`），调用点（cellForRow）同步改掉。

真机待验：网关卡三行是不是一张整卡、只有两条分隔线没有行间缝；保活着色还在（运行绿/停止红）；图标、分段线、值列、箭头不变；转屏/刷新后卡片不散。

## 第十四轮（v14）：主界面每行左侧加系统图标，分隔线左端跟着文字走

改动范围：`app/WBGlass.h`（加一个声明）、`app/WBGlass.m`（新 helper + 分隔线 leading 改锚点）、`app/WBStatusViewController.m`（8 行设图标 + `longRowInTable:` 扩两个参数 + 3 个调用点）、`CHANGES.md`。其余（v13 的分隔线/玻璃/黑线修复、b50 的着色、标题/间距、药丸、顶栏、弹窗、业务逻辑、`go/`、`scripts/`、`Assets`、`Info.plist`、端口、包名、URL scheme）一律不动。

### 图标映射表（用户已确认，就按这套）

| 行 | 符号 | 方块颜色 |
|---|---|---|
| 网关 · 端口 | number | systemBlue |
| 网关 · API | link | systemGreen |
| 网关 · API Key | key.fill | systemOrange |
| 保活 · 静音音频 | speaker.slash.fill | systemIndigo |
| 今日积分 · 今日 | star.fill | systemYellow |
| 帐号池 · 帐号池 | person.2.fill | systemPurple |
| 模型 · 模型 | cpu | systemTeal |
| 日志 · 日志 | doc.text.fill | systemGray |

### 渲染方式

新 helper `WBSectionRowIcon(NSString *systemName, UIColor *tileColor)`（`app/WBGlass.h/.m`，没新建文件）：用 `UIGraphicsImageRenderer` 按 main screen scale 画 28x28pt 彩色圆角方块（圆角约 6pt，填 tileColor），中间画白色 SF Symbol（`UIImageSymbolConfiguration` pointSize 约 18、weight semibold，居中）。systemName 为 nil/空串或 tileColor 为 nil 返回 nil。设法照设置页：彩色方块 + 白色符号。

### 设图标的地方（8 行，每行都设，复用不残留）

- `gatewayCellForRow:` 的 switch 三行（端口 / API / API Key）各设一个——三行共用 reuse id "gw"，每行进 switch 都设，不会串。
- `buildCell:` section 1（静音音频）和 section 2（今日）各设一个。
- `longRowInTable:` 扩两个参数（iconName、iconColor），helper 里设 `cell.imageView.image`；三个调用点（section 3 帐号池 / section 4 模型 / section 5 日志）各传自己的图标。

### 分隔线左端：从固定 +16 改成锚到文字左沿

`app/WBGlass.m` `WBApplySectionCard` 里分隔线 leading 约束从 `contentView.leadingAnchor constant:16` 改成 `cell.textLabel.leadingAnchor`（无常量）。有图标时文字顶到图标右边、分隔线左端也跟过去（约 52pt，和设置页一样）；没图标时文字在 16pt，分隔线左端也在 16pt。v14 之前是固定 +16，加图标后文字右移、固定值就对不上了，所以改成锚到文字。trailing 保持 -16（v13 已改，没动）。注释同步写清。

真机待验：每行左侧图标显示（彩色方块 + 白色符号，8 行齐全）；分隔线左端对齐文字左沿（图标右边约 52pt 处）；值列、箭头、保活着色不变。

## 第十三轮（v13）：分隔线右端也缩进 16pt（v12 写成贴边是错的）

改动范围：只改 `app/WBGlass.m` 一行（分隔线 trailing 约束）+ 注释 + `CHANGES.md`。其余（v12 的分隔线、玻璃、黑线修复、b50 着色等）原样不动。

### 错在哪
v12 把分隔线 trailing 写成贴卡片右沿（`constant: 0`）。用户问“右边没缩进吗”，随后发来三张原生图：设置通用页浅色、设置通用页深色、Minis 服务商页深色。逐像素实测三张图里的分隔线：卡片右沿 1130，分隔线右端都在 1082 停住，差 48px = **16pt**——原生分隔线右端离卡片右沿 16pt，不是贴边。三张图（浅色/深色/Minis）右缩进都是 16pt。v12 的“右边贴边”是我说错了，当场认。

### 左端：和文字左沿对齐
用户确认两点：“左侧缩进是和文字对齐”“我是没设置图标的”。本 App 的行没有图标，文字就从 16pt 起，所以分隔线 leading +16 就是和文字对齐（设置页里文字被图标顶到 52.7pt 处，分隔线左端也跟到 52.7pt——对齐的是文字，不是固定数值；Minis 里文字在 36pt 处，分隔线左端也在 36pt）。本轮左端不动，仍是 +16。

### 改法
`app/WBGlass.m` `WBApplySectionCard` 里分隔线 trailing 约束改成 `constant:-16`（左 +16、右 -16，两边对称）。注释同步写清实测依据。

真机待验：网关卡分隔线左右两端是不是各缩进 16pt（左对齐文字、右离卡边 16pt），和设置页并排看齐不齐。

## 第十二轮（v12）：分隔线改回画在玻璃之上，API 行两侧黑线消除

改动范围：`app/WBGlass.m`（`WBApplySectionCard` 一处）、`app/WBStatusViewController.m`（一行）、`CHANGES.md`。基底是用户 b50（build 50，含他自己的着色/去标题/间距改动，本轮没动那些）。未动：`app/WBStatusCard.h/.m`（用户自己的滑动药丸）、顶栏启停按钮、弹窗（`WBListPopup` / `WBCreditDetail` / `WBInputPopup`）、弹窗投影、保活着色（`WBApplySectionCardTint` 及其调用）、其余玻璃函数（`WBGlassMake` / `WBApplyGlassContainer` / `WBApplyGlassContainerClear` / `WBApplyPopupCardShadow`）、业务逻辑、`go/`、`wb2api/`、`web/`、`internal/`、`scripts/`、`app/Assets.car`、`app/Assets.xcassets/`、`Info.plist`、端口、包名、URL scheme。

用户真机截图（浅色，网关卡 3 行：端口 / API / API Key）两个问题。对照图是手机系统设置的原生卡片。

### 问题 1：分隔线“完全没有原生的效果，模糊不清也没有缩进”

根因：源码把 v11 的自定义分隔线删了，改走表格原生分隔线（`app/WBStatusViewController.m:213-214`，`separatorStyle = UITableViewCellSeparatorStyleSingleLine` + `separatorColor`）。但原生分隔线是表格画在 cell 底下的，而每行 `contentView` 里都有一整块液态玻璃（`UIVisualEffectView`）盖在上面——玻璃把底下的原生分隔线模糊掉了，crisp 的 1px 线变成模糊的灰带；用户看到的“线”其实是相邻两行玻璃之间的接缝，玻璃是整行宽，所以没有缩进、横贯整卡。原生分隔线自带的 16pt 左缩进就这么丢了。

修法（Minis 同款思路）：分隔线是显式画在视图层级里的细线，画在玻璃之上，从不依赖玻璃底下的系统分隔线（OpenMinis：`Divider()` / 0.75pt hairline，画在背景/玻璃之上；另注玻璃片合并不了跨行）。

- `app/WBGlass.m` `WBApplySectionCard`：恢复自定义分隔线（复用 tag 9002，`kWBSectionDividerTag`）。每行只建一次，挂在 `cell.contentView` 上、在玻璃容器之上，玻璃模糊不到它。1px 高（`1.0 / UIScreen.mainScreen.scale`）、`backgroundColor = [UIColor separatorColor]`、leading = `contentView.leading +16`、trailing 贴 `contentView.trailing`、bottom 对齐 `contentView.bottom`、末行隐藏（`hidden = !showDivider`）。删掉那段“`old.hidden = YES`”的逻辑。
- `app/WBStatusViewController.m`：`separatorStyle` 改回 `UITableViewCellSeparatorStyleNone`，删掉 `separatorColor` 那行。原生分隔线画在 cell 底下会被每行玻璃模糊掉，不再用。

### 问题 2：API 那一行（中间行）卡片左右两边各有一条黑线（“被污染”）

根因：源码把分区卡片玻璃的圆角实现从 v11 的 layer 方式（`layer.cornerRadius` + `maskedCorners` + `clipsToBounds`）改成了 iOS 26 新 API `cornerConfiguration`（`UICornerConfiguration`）。`cornerConfiguration` 会让玻璃沿着自身形状画一圈可见边缘；中间行是方角矩形（`WBCornersNone`），这圈边缘就是一个锐利矩形，左右两边读成两条竖直黑线。首行/末行有圆角，边缘不显眼，所以只有中间行（API）中招。源码还删了 v11 的 1pt 重叠，行间缝隙也露出来了。

修法：

- `app/WBGlass.m` `WBApplySectionCard`：分区卡片玻璃改回 layer 圆角，不再设 `cornerConfiguration`。新增 static helper `WBSectionCardGlass()`：`UIVisualEffectView` + `[UIGlassEffect effectWithStyle:UIGlassEffectStyleRegular]`（直接调，和 b50 现有写法一致），`translatesAutoresizingMaskIntoConstraints = NO`，`userInteractionEnabled = NO`，`clipsToBounds = YES`，`layer.cornerRadius = 18`，`layer.cornerCurve = (CALayerCornerCurve)@"continuous"`（字符串写法，不链接那个常量，和 v11 一致）。新增 static helper `WBSectionCardCorners()` 按 `WBSectionCardPosition` 设 `layer.maskedCorners`：Top = 左上 + 右上，Bottom = 左下 + 右下，Middle = 0，Single = 四个全有。加了 `#import <QuartzCore/QuartzCore.h>`（maskedCorners 常量用）。
- 玻璃约束恢复 v11 的 1pt 重叠：top constant -1、bottom constant +1（leading/trailing 仍贴容器边），相邻行玻璃重叠 2pt、接缝不可见。

### 真机待验

- 网关卡两条分隔线是否清晰、且左缩进 16pt（对照系统设置图）。
- API 行左右两边的黑线是否消失。
- 深色下分隔线是否可见。
- 分区卡行间接缝是否不可见。
- 保活卡着色是否还在（运行浅绿、停止浅红）。

## 第十一轮（v11）：彻底重做——只走原生系统玻璃，26 以下手绘高光全部删掉，深浅两色都有效果

改动范围：`app/WBGlass.h`、`app/WBGlass.m`（重写）、`app/WBListPopup.h`（注释）、
`app/WBListPopup.m`、`app/WBCreditDetail.m`、`app/WBInputPopup.h`（新增）、
`app/WBInputPopup.m`（新增）、`app/WBStatusViewController.m`（只动三处）。
未动：`WBServer.*`、`WBAccounts.*`、`WBLog.*`、`WBAudioKeepAlive.*`、`WBAppDelegate.*`、
`main.m`、包名 `com.mickeu.raccoongw`、`Info.plist`、端口 17867、`Assets.car` /
`Assets.xcassets`、所有业务逻辑（账号增删、签到、积分、模型列表、日志、启停接口调用）、
行高（`fitHeightsToScreen`）、圆角数值、背景（深色纯黑 / 浅色 RGB 232,232,240）。

### 用户的要求（原话，优先于任务书）

> "你完全按minis的来改就行，包括卡片，按键，输入框，弹窗背景，弹窗卡片，按键"
> "现在是深色模式下完全没效果，当然，浅色模式下也要改"
> "它打包出来的效果又是一塌糊涂，完全没效果"
> "所以才要请你完全改一次，只让它打包"
> "26以下的手绘高光效果全去掉不要"
> "你讲是我要求的"
> "不需要适配低版本"
> "我是27.0"

- **全部按 Minis 改** — ✅ 卡片、按键、输入框、弹窗背景、弹窗卡片、按键，全部只用原生
  系统玻璃（`UIGlassEffect`），不再手写任何"画玻璃"的层。
- **深色完全没效果，必须修；浅色也要改** — ✅ 见"深色没效果的根因与修法"。
- **只让它打包** — ✅ 本轮是完整重写，用户只负责构建打包；我方只做语法自检，不编译链接产物。
- **26 以下手绘高光全去掉、不要低版本适配** — ✅ 这是用户的明确要求（覆盖任务书里
  "26 以下允许保留现有回退"）。v11 没有版本分叉、没有 26 以下回退、没有手写高光覆层：
  本体渐变、亮带、光斑、底阴影、手写描边、手写渐变，全部删掉，一个字节不留。
  用户在 iOS 27.0 上。
- **"模型"卡特别高** — 不在本轮单独修（用户 23:44 发截图后说了"没说你""说错了"，已收回）；
  但 §2.5 分区卡整块化会覆盖它。

### 深色没效果的根因与修法

v10 打包出来深色纯黑背景上完全没效果。根因两条（都已定位）：

1. **v10 没显式设 style**。v10 用的是 `[[UIGlassEffect alloc] init]` 默认配置，
   没显式设 `UIGlassEffectStyle`。默认配置不等于 Regular 的可见边缘——纯黑背景上
   模糊采不到东西，玻璃可见度全靠系统自己画的边缘高光；默认配置下这条高光弱到看不见，
   就读成"完全没效果"。修法：显式设 style——卡片/弹窗卡/数据条一律 Regular，
   顶栏按钮/关闭按钮一律 Clear + interactive（见"两档 style 各用在哪"）。
2. **玻璃必须真的挂上去，且只能有一层**。v10 的分叉在 26+ 路径里把高光覆层整个跳过，
   但玻璃层本身仍是默认配置；玻璃在，但 style 不对，所以深色下看不见。修法：
   `WBGlassEffectMake(style, interactive, tint)` 用 `NSClassFromString(@"UIGlassEffect")`
   取类、`objc_msgSend` 调 `+effectWithStyle:`（`performSelector` 传不了 NSInteger 参数）、
   `respondsToSelector` + KVC 设 `interactive` / `tintColor`；拿不到类返回 nil
   （不再回退手写高光，调用方拿到 nil 就当没有玻璃，不崩溃）。Minis 的做法就是显式 Regular
   （`.glassEffect(.regular, in:)`），v11 按这个对。

浅色也要改：同理——v10 默认配置在浅色下也弱，显式 Regular 后边缘才和 Minis 一致；
同时遮罩 0.2 → 0.12（Minis 的遮罩很轻，靠玻璃自身的模糊分离层级）。

### 两档 style 各用在哪

- **Regular**（`UIGlassEffectStyleRegular` = 0）：贴内容的底板——主界面分区卡、
  弹窗主卡（帐号池 / 模型 / 积分 / 日志）、弹窗内数据条、Tokens 行、输入条胶囊。
  `interactive = NO`，`tintColor = nil`。
- **Clear + interactive**（`UIGlassEffectStyleClear` = 1，`isInteractive = YES`）：
  浮在内容上的小控件——顶栏「启动/停止」按钮（tint = systemBlue 8%，按下时系统自己加深）、
  弹窗关闭按钮（积分弹窗 44 高胶囊、列表弹窗 44 高胶囊）、输入弹窗的"眼睛"按钮
  （玻璃小圆 28 / 圆角 14）、输入弹窗底部取消/添加按钮（高 40、圆角 20）。
  按下靠系统扩散反馈，不自己改 alpha / transform（积分弹窗关闭按钮原来手写的
  alpha 0.6 按压动画已删掉）。
- 兜底：`NSClassFromString` / `respondsToSelector` 拿不到 Clear 就退回 Regular；
  拿不到 `UIGlassEffect` 类返回 nil（不回退手写高光）。
- style 值不直接写符号：代码里不出现 `UIGlassEffectStyleRegular` /
  `UIGlassEffectStyleClear`（16.5 SDK 里没有这两个符号，直接引用会让 16.5 SDK 自检不过），
  用 `WBGlassStyle` 枚举（Regular = 0、Clear = 1）传值。

### 改了什么（按文件）

**`app/WBGlass.h` / `app/WBGlass.m`（重写，主要改动面）**
- 删掉版本分叉、SystemMaterial 回退、手写描边颜色函数、手写高光覆层整个类
  （本体渐变、亮带、光斑、底阴影）。全文件禁止：`CAGradientLayer`、`borderWidth`、
  手写描边、手写渐变、多重阴影——没有回退了，这些是全文件禁，不是只禁 26+ 路径。
- 新增 `WBGlassStyle` 枚举（Regular = 0、Clear = 1）、`WBGlassViewClear(radius, tint)`、
  `WBApplyGlassContainerClear(host, radius, inset, tint)`、`WBApplyPopupCardShadow(card)`。
- `WBGlassEffectMake(style, interactive, tint)`：见上。玻璃视图只设圆角 +
  continuous 曲线 + 裁剪，无描边、无高光。
- `WBApplySectionCard`：分区卡整块化选的是任务书允许的落点——相邻行玻璃之间上下各外扩
  1pt（top -1、bottom +1），两层重叠 2pt，接缝不可见。没选 `UIGlassContainerEffect`
  悬浮容器：Minis 自己在 List 里也合并不了跨行玻璃（SidebarSurfaces.swift 的
  FolderSurface 用采样常数深 18/18/18、浅 252/252/252，并写明 "glass pieces cannot
  merge across List rows"）；UITableView 里跨分区的悬浮容器涉及 z 轴与 frame 跟踪，
  语法自检验不了、真机风险高。1pt 外扩是任务书 §2.5 明确允许的落点。
  "只圆外侧两角"逻辑（`WBSectionCardPosition` + maskedCorners）保持，圆角 18 不变。
- `WBBackgroundColor()` / `WBApplyBackground()` / `WBApplyValueRowAccessory()` 原样保留。
  弹窗卡软投影 `WBApplyPopupCardShadow`：black 0.14、radius 28、offset (0,8)，仅弹窗、仅此一处。
- 签名保留：`WBGlassView` / `WBGlassViewPopup` / `WBApplyGlassContainer` /
  `WBApplyGlassContainerPopup` / `WBApplySectionCard` / `WBApplyValueRowAccessory` /
  `WBBackgroundColor` / `WBApplyBackground`。

**`app/WBListPopup.m` / `app/WBListPopup.h`**
- 遮罩 0.2 → 0.12（black 0.12，浅深同值，不再分浅 0.2 / 深 0.35）。
- `_card` 加 `WBApplyPopupCardShadow(_card)`（软投影）。
- 胶囊按钮（44 高、圆角 23）玻璃改 `WBApplyGlassContainerClear(wrap, 23, 0, nil)`。
- 头注释更新（遮罩值）。

**`app/WBCreditDetail.m`**
- 关闭按钮改 `WBApplyGlassContainerClear(wrap, 23, 0, nil)`；删掉 `closePressDown:` /
  `closePressUp:` 的 alpha 0.6 按压动画及 targets。
- 遮罩由动态（浅 0.2 / 深 0.35）改 flat black 0.12。
- 卡片 `clipsToBounds` YES → NO 并加 `WBApplyPopupCardShadow(card)`（投影要露出来）。
- 数据条（`cardWithContent`）仍走 `WBApplyGlassContainerPopup`（现为 Regular），圆角 16 不变。

**`app/WBInputPopup.h` / `app/WBInputPopup.m`（新增）**
- 沿用 `WBListPopup` 外壳：居中、CrossDissolve、遮罩 0.12、玻璃卡圆角 28、
  宽 = 屏宽 - 48、高 ≤ 70% 屏高、点遮罩关闭。不用 sheet。
- 输入条：每条一个 `WBApplyGlassContainer(bar, 16, 0)` 玻璃胶囊，高 44，
  内部 `UITextField` 左缩进 14、字号 15、`clearButtonMode = WhileEditing`，
  tintColor 系统默认；手机号 + 密码上下间距 10（`setCustomSpacing:10 afterView:`），
  各自独立玻璃。密码条 `secureTextEntry = YES`，右侧"眼睛"按钮（玻璃小圆 28 / 圆角 14，
  `WBApplyGlassContainerClear`）切换明文（切换时保存/恢复文本、保持 first responder，
  图标 eye ↔ eye.slash）。回车键：手机号 → Next 切到密码、密码 → Done 收键盘。
- 底部按钮行：两个玻璃胶囊并排（左"取消" secondaryLabelColor、右"添加" labelColor；
  确认弹窗右键用 systemRedColor，破坏性操作，和原来 `UIAlertActionStyleDestructive`
  的红色一致），高 40、圆角 20，Clear + interactive。
- 键盘：`keyboardWillChangeFrame` 调整卡片 centerY 约束（跟随系统 duration + curve，
  curve << 16 转 options），收起回位；卡片底边与键盘顶保持 16pt 间距。
- "添加"/"确认"先 dismiss、completion 里回调 onAdd/onConfirm（与原来 UIAlertAction
  点后自动 dismiss、toast 随后出现的时序一致）；取消与点遮罩只 dismiss。

**`app/WBStatusViewController.m`（只动三处 + 一处注释）**
- 加 `#import "WBInputPopup.h"`。
- 顶栏按钮 wrap 的 `WBApplyGlassContainer(wrap, 14, 0)` 改
  `WBApplyGlassContainerClear(wrap, 14, 0, systemBlue 8%)`（Clear + interactive，
  tint = `[[UIColor systemBlueColor] colorWithAlphaComponent:0.08]`）。
- `promptAddAccounts`（:847）改用 `WBInputPopup`，行为不变：
  `[WBAccounts parseInput:]`，空 → toast "没识别到手机号"，否则 `addPhones:password:completion:`
  + toast + `reloadAccounts`。密码留空沿用旧值（`addPhones` 里 nil/空 = 沿用已有共用密码）。
- `confirmRemoveAccountAtIndex:`（:886）改用 `WBInputPopup` 确认弹窗，行为不变
  （`removePhoneAtIndex:` + toast + `reloadAccounts`），点遮罩取消。
- `toast:`（:902）不动（系统 alert 即可）。
- `traitCollectionDidChange:` 附近提到手写高光覆层的过期注释已更新
  （玻璃描边/高光重取机制已不存在）。
- `WBApplySectionCard` 调用点（:544）不用改（1pt 外扩在 `WBGlass.m` 内部）。
- 不碰 `fitHeightsToScreen` 行高、不碰业务逻辑。

### 禁用项 grep（代码文件 *.m / *.h，CHANGES.md 历史章节的文档提及不计）

- `@available` → 0；`CAGradientLayer` → 0；`borderWidth` → 0；
  `UISheetPresentationController` / `detents` / `pageSheet` / `formSheet` → 0；
  手写高光覆层类名 → 0；版本分叉函数名 / `SystemMaterial` → 0。
- 所有新建 `UIVisualEffectView` 只在 `WBGlass.m` 里出现（玻璃视图的
  `initWithEffect:` 与 `WBGlassView` / `WBGlassViewClear` 两处创建点）。
- 改动文件无 `NSLog` 调试输出。
- 注：`app/CHANGES.md` 的 v2–v10 历史章节里仍有上述词的文档提及（当时各轮的说明，
  原样保留），那是历史记录不是代码；代码文件里是 0。

### 语法自检

- 16.5 SDK + clang-18（主自检，`-target arm64-apple-ios15.0`）：
  带桩头全量 11/11 PASS（`app/*.m` 全部）；不带桩头改动文件 5/5 PASS
  （`WBGlass.m`、`WBListPopup.m`、`WBCreditDetail.m`、`WBInputPopup.m`、
  `WBStatusViewController.m`）。
- 桩头 `/tmp/wbg-stub/libwbgateway.h` 已按实际调用点修正：`WBG_Start` 是
  `(const char *configPath, int port)` 两个参数（之前重建的桩头只写了一个参数，
  导致 `WBServer.m` 自检 FAIL；修正后全量 11/11）。桩头不在交付包内。
- 26.5 SDK 第二道自检没跑成：本 VM 里的 iPhoneOS26.5.sdk 不完整，缺
  `UIUtilities` framework（它的 UIKit 头文件 `UIKitDefines.h` 引用
  `<UIUtilities/UIDefines.h>`，文件不存在），7 个文件都卡在这一处——是 SDK 不全，
  不是代码问题。`UIGlassEffect.h` 本身已直接读过（Regular = 0、Clear = 1、
  `+effectWithStyle:`、`interactive`、`tintColor`），API 事实已核实。
- 中间修过两个自检错误：(1) `WBInputPopup.m` 的 `textField:&_phoneField` 在 ARC 下
  不能把实例变量地址传给 `__autoreleasing` 写回参数——改成局部 `__autoreleasing`
  临时变量再赋值给 ivar；(2) 桩头 `WBG_Start` 参数个数不对（见上）。

### 真机验证（用户在 iOS 27 / iPhone 15 Pro 上验，下面这几张图）

- 主界面深色一张、浅色一张：6 个分区卡各是完整一整块、圆角无断口、行间无玻璃接缝、
  滚动时卡片不跟行跑；深色下玻璃必须有效果（边缘高光可见，不能再是"完全没效果"）。
- 弹窗（帐号池 / 模型 / 日志 / 积分 / 添加账号）各一张：遮罩轻（0.12）、卡片浮起、
  关闭按钮可交互、三处造型一致。
- 输入弹窗一张：两条玻璃输入条、密码眼睛可切、键盘弹出卡片上移不被遮挡、取消/添加都正常回写。
- 深浅两色各截一张图，和 Minis 同场景截图并排对比，玻璃厚薄/边缘/明暗一致。
- 本 VM 上无法验证的：真机深浅两色效果、输入弹窗键盘行为、顶栏按钮按下反馈。

## 第十轮（v10）：照抄 OpenMinis 方案——iOS 26+ 只用系统玻璃，26 以下原样回退

改动范围：`app/WBGlass.h`、`app/WBGlass.m`（分叉 + 注释）。未动：`app/WBStatusViewController.m`、
`app/WBCreditDetail.m`（调用点一个字没动，两条路都走同一套 API）、`go/`、`scripts/`、
`app/Assets.car`、`app/Assets.xcassets/`、`Info.plist`、背景（深色纯黑 / 浅色 RGB 232,232,240）、
遮罩（浅色 0.2 / 深色 0.35）、对齐、分隔线、17pt Tokens、所有数据与文案、所有行为。
"模型"卡特别高的问题不在本轮范围（用户 23:44 发截图后说了"没说你""说错了"，已收回；
而且当前代码里根本没有"模型"分区，`numberOfSections` 返回 5，那张卡不在我方源码里）。

### 用户的要求（原话）与落点

> "https://github.com/OpenMinis 请上这看看，这是开源仓库，看它的高光是怎么实现的，照抄它的方案，谢谢"

- **去 OpenMinis 看高光怎么实现** — ✅ 仓库已克隆在 `~/workspace/openminis-research/`（只读，
  别改它），下面三处原文已逐字核实，照抄。
- **照抄它的方案** — ✅ 见下：iOS 26+ 只用系统玻璃，手写描边/阴影/高光全撤；26 以下原样保留。

### OpenMinis 的方案（原文，已核实）

核心结论（三处原文一致）：**iOS 26+ 只用系统液态玻璃，不手写描边、阴影、高光**——
系统玻璃自己画边缘（高光）和立体感；手写的那套叠在系统玻璃上面会读成一圈暗晕、显得脏。
iOS 26 以下：原样保留旧的填充 + 描边 + 阴影（不透明底、描边、阴影，一个字节都不改）。

1. `src/ios/Views/Chat/AIChatView/Composer/ComposerSurface.swift`（FloatingCircleButtonSurface）：
   > "No hand-rolled stroke or shadow — the material draws its own edge and lift, and stacking the old ones reads as a dark halo (FAB finding)."
   iOS 26+ 只写 `.glassEffect(.regular.interactive(), in: .circle)` + `.contentShape(Circle())`；
   26 以下原样保留旧的圆盘（填充 + 描边 + 阴影，一个字节都不改）。
2. 同文件（ComposerSurface）：
   > "The two hand-rolled shadows are dropped on the glass path (Liquid Glass renders its own edge and shadow; stacking the old ones reads as a dark halo — the same finding as the FAB conversion)."
   iOS 26+ 只写 `.glassEffect(.regular, in: shape).clipShape(shape)`；26 以下保留原填充 + 两道阴影。
3. `src/ios/Views/ContentView/ContentView+FAB.swift`（fabCircleSurface）：
   > "The old manual `.shadow` is dropped on that path on purpose — Liquid Glass renders its own shadow/edge, and stacking the hand-rolled one on top reads as a dark halo rather than depth."
   iOS 26+ 只写 `.glassEffect(tint ?? .regular, in: .circle)` + `.contentShape(.circle)`；
   26 以下保留原不透明圆盘 + 阴影，不变。

次要参考（`src/ios/Views/ContentView/Sidebar/SidebarSurfaces.swift`，只作参考，本轮不用）：
SearchBarSurface 在 iOS 26+ 只写 `.glassEffect(.regular, in: .capsule)`，明确
"no .shadow: the material carries its own"；FolderSurface 对 List 里合并不了的玻璃
用实测采样常数（深 RGB 18/18/18、浅 RGB 252/252/252）+ 边缘高光细线（深白 0.30 /
浅黑 0.08，0.75pt），并写明 "True glass sits nearly on the background and lets the
edge hairline do the lifting — that IS the lightweight look." 这是 List 滚动闪烁的特例，
主方案仍是上面那条；v10 先按主方案做。

### 两条路的确切行为

|  | iOS 26+（UIGlassEffect 可用） | iOS 26 以下 |
|---|---|---|
| 玻璃本体 | UIVisualEffectView + UIGlassEffect（默认配置，不调 tint/style） | SystemMaterial 模糊（v9 原样） |
| 高光覆层 WBCardHighlightView | **不存在**（`_highlight` 为 nil，不建） | 原样保留（本体渐变 + 16pt 亮带 + 28pt 光斑 + 6pt 底阴影，v9 数值） |
| 自定义描边 | **不存在**（borderWidth 保持 0，不设 borderColor） | 原样保留（1/scale，浅 0.08 / 深 0.15） |
| 圆角 / 圆角曲线 | 保留（radius + continuous，形状仍是我们给的） | 同左 |
| v9 弹窗背景 | **没了**（见下） | 保留（浅灰 232 / 深纯黑，alpha 0.50） |
| 分区卡圆角掩码 | 玻璃层照常按位置改 | 玻璃层 + 高光覆层一起改 |

- **分叉点**（`app/WBGlass.m`）：新增 `WBIsLiquidGlass()`——`NSProcessInfo isOperatingSystemAtLeastVersion {26,0,0}`
  且 `NSClassFromString(@"UIGlassEffect")` 非空才为 YES（版本判断沿用 `WBEffect()` 里已有的办法，
  不用编译期版本判断、不引入 `__isPlatformVersionAtLeast`；UIGlassEffect 仍经 NSClassFromString 取）。
  `WBEffect()` 改走这个分叉；`WBGlassEffectView initWithEffect:cornerRadius:popup:` 里 26+ 路径
  在设好圆角后直接返回，不设描边、不建高光；回退路原样走描边 + 高光。
  `traitCollectionDidChange:` / `didMoveToWindow` 只在回退路重取描边色；
  `wb_applySectionCardPosition:radius:` 里高光覆层的圆角/显隐只在 `_highlight` 非空时改
  （26+ 路径只改玻璃层自己的圆角掩码）。
- **覆盖面**：这条路覆盖所有玻璃面——主界面分区卡、底部两个按钮、弹窗卡片、数据条、
  Tokens 行、关闭按钮——因为它们都走 `WBGlassView / WBApplySectionCard / WBApplyGlassContainer(Popup)`，
  调用点一个字没动。app 里没有其它手写描边/阴影在玻璃面上（已 grep 核实，只有
  `WBGlass.h:24` 一处注释提到 borderColor）。

### v9 弹窗背景的后果（照抄方案的必然结果，不是漏改）

v9 的弹窗背景（浅灰 232 / 深纯黑）是手写高光覆层**本体渐变**的一部分，所以 iOS 26+ 路径里
它随高光覆层一起没了——弹窗在 iOS 26+ 上就是系统玻璃，和 Minis 自己的弹窗一样，
没有"弹窗背景色"这个概念了；v9 的填充只留在 iOS 26 以下的回退里。
弹窗在 26+ 上和主界面卡片一样，都是同一块系统玻璃（`WBApplyGlassContainerPopup` 和
`WBApplyGlassContainer` 在那条路上没有区别）。

### v10 验证（本机语法自检，2026-11-10）

- 环境：clang-18 18.1.3 在位；iPhoneOS16.5.sdk 在位（`~/workspace/cloudflared-ios-test/ios-sdks/`）。
- 桩头：`/tmp/wbg-stub/libwbgateway.h` 被系统清掉过一次，已按原样重建（6 个 WBG_* 声明），不在交付包内。
- 带桩头全量 8 个 `app/*.m`：**PASS=8 FAIL=0**。
- 不带桩头改动文件 `app/WBGlass.m`：**PASS=1 FAIL=0**。
- 禁用项 grep 零命中：`@available`、`kCACornerCurveContinuous`、`kCAGradientLayerRadial`、
  `kCAGradientLayerAxial`、`UISheetPresentationController`、`FormSheet`、
  `SystemThickMaterial`、`detent`；`DisclosureIndicator`、`pageSheet` 只在注释里出现；
  `radial` 只以字符串字面量 `@"radial"` 出现（`WBGlass.m:137` 代码 + 两处注释）。
- diff v9 → v10：只改 2 个文件（`app/WBGlass.h`、`app/WBGlass.m`）；`app/WBStatusViewController.m`、
  `app/WBCreditDetail.m` 与 v9 逐字节一致。
- **本 VM 上无法验证的（真机视觉，需用户验看）**：iOS 26+ 上系统玻璃是不是真像 Minis
  （边缘高光、立体感、通透）、iOS 26 以下回退是不是和 v9 一样（高光/描边/弹窗背景全在）。

## 第九轮（v9）：弹窗背景改成主背景色（浅灰 / 纯黑），其它不变

改动范围：`app/WBGlass.h`、`app/WBGlass.m`（恢复弹窗变体/开关，只改背景色）、
`app/WBCreditDetail.m`（三处改走弹窗变体：弹窗卡片、数据条、关闭按钮）。
未动：`app/WBStatusViewController.m`（主界面一概不动，主界面背景也不动）、`go/`、
`scripts/`、`app/Assets.car`、`app/Assets.xcassets/`、`Info.plist`、辉光（亮带/
光斑）、底部内阴影、描边、遮罩（浅色 0.2 / 深色 0.35）、对齐、分隔线、17pt Tokens、
所有数据与文案、所有行为。

### 用户的要求（原话）与落点

> "这两个弹窗的背景一直没换，浅色背景换灰色，深色背景换纯黑色，其它不变。"

> "是两个弹窗的背景，主界面背景不换，也就是改成和主背景一样的颜色。"

- **两个弹窗的背景一直没换** — ✅ 见下：v8 整体调轻也没动背景色，弹窗卡片、数据条、
  Tokens 行、关闭按钮在截图-v9 里还是白色（浅色）/深灰（深色）；v9 只改背景色。
- **浅色背景换灰色，深色背景换纯黑色，其它不变** — ✅ 见下：浅色弹窗背景改成
  RGB(232,232,240)，深色弹窗背景改成纯黑；辉光、阴影、描边、遮罩全部不动。
- **主界面背景不换，改成和主背景一样的颜色** — ✅ 见下：主界面（WBStatusViewController.m）
  一个字没动，主界面背景（深色纯黑 / 浅色 RGB 232,232,240）也不动；弹窗背景色
  的色值直接取主背景色的色值。

### 改法与确切数值

| 部位 | v8 | v9 | 说明 |
|---|---|---|---|
| 弹窗本体渐变浅色 | 顶纯白 → 底 0.97，alpha 0.50 | **顶底同色 RGB(232,232,240)，alpha 0.50** | 平色，和主背景一个颜色 |
| 弹窗本体渐变深色 | 顶 0.50 → 底 0.47，alpha 0.50 | **顶底同色纯黑，alpha 0.50** | 平色，和主背景一个颜色 |
| 弹窗顶部亮带 | 浅 0.35 / 深 0.12 | **不动** | 和主界面卡片完全一样 |
| 弹窗顶部光斑 | 浅 0.18 / 深 0.06 | **不动** | 同上 |
| 弹窗底部内阴影 | 6pt，浅 0.02 / 深 0.03 | **不动** | 同上 |
| 弹窗描边 | 浅 0.08 / 深 0.15，宽 1/scale | **不动** | 同上 |
| 遮罩 | 浅 0.2 / 深 0.35 | **不动** | 同上 |
| 主界面卡片填充 | 浅白→0.97、深 0.50→0.47 | **不动** | 主界面一个字没动 |

- **实现**（`app/WBGlass.h` / `app/WBGlass.m`）：恢复一个只管背景色的弹窗开关——
  `WBCardHighlightView` 加 `initWithCornerRadius:popup:`（`_popup` 开关，现有
  `initWithCornerRadius:` 委托它、popup=NO）；`WBGlassEffectView` 加
  `initWithEffect:cornerRadius:popup:`（现有 init 委托它、popup=NO），透传给高光覆层；
  新增 `WBGlassViewPopup` 与 `WBApplyGlassContainerPopup`，`WBApplyGlassContainer`
  重构成内部共享实现 + popup 开关。`applyHighlightColors` 里只分支本体渐变：
  `_popup` 时浅色顶底同色 RGB(232,232,240)、深色顶底同色纯黑，alpha 仍是 0.50；
  辉光（亮带/光斑）与底部内阴影的数值在分支之外统一取，和主界面卡片完全一样。
  这和 v6 的 popup 变体（浅色更灰、整套都不同）不一样：v9 的变体只分背景色，
  辉光/阴影/描边和主界面是同一套。
- **调用点**（`app/WBCreditDetail.m`，三处）：弹窗卡片 `WBApplyGlassContainerPopup(card, 28, 0)`、
  数据条 `WBApplyGlassContainerPopup(wrap, 16, 0)`（`cardWithContent`，两条数据条 +
  Tokens 行共用）、关闭按钮 `WBApplyGlassContainerPopup(wrap, 23, 0)`。
  主界面的 `WBApplySectionCard` 与底部两个按钮仍走标准版（`WBGlassView(18)` /
  `WBApplyGlassContainer`，popup=NO），填充不变。
- **alpha 沿用本体 0.50 的理由**：任务书定的是色值和主背景一样、alpha 沿用本体 0.50。
  0.50 的灰/黑盖在遮罩变暗的主界面模糊上，仍透一半——玻璃的通透还在；如果改成
  不透明（alpha 1.0），模糊会被挡死、弹窗变死板色块，违背"玻璃上不叠不透明底色"。
  深色弹窗是黑 @ 0.50，盖在遮罩变暗的纯黑底模糊上，有效接近纯黑、边缘仍靠描边
  （深白 0.15）与顶部辉光（深 0.12）衬出来。
- **为什么只在本体渐变里改，不改 WBBackgroundColor、不改遮罩**：`WBBackgroundColor`
  是主界面表格的背景，弹窗不在那张表上，改它影响不到弹窗；遮罩是弹窗后面那层
  黑，改遮罩会同时改掉主界面变暗的程度、牵连对比。弹窗背景就是它自己那层
  高光覆层的本体渐变，只分这一支最准、牵连最小。

### v9 验证（本机语法自检，2026-11-10）

- 环境：clang-18 18.1.3 在位；iPhoneOS16.5.sdk 在位（`~/workspace/cloudflared-ios-test/ios-sdks/`）。
- 桩头：`/tmp/wbg-stub/libwbgateway.h` 在位（6 个 WBG_* 声明），不在交付包内。
- 带桩头全量 8 个 `app/*.m`：**PASS=8 FAIL=0**。
- 不带桩头改动文件 `app/WBGlass.m`、`app/WBCreditDetail.m`：**PASS=2 FAIL=0**。
- 禁用项 grep 零命中：`@available`、`kCACornerCurveContinuous`、`kCAGradientLayerRadial`、
  `kCAGradientLayerAxial`、`UISheetPresentationController`、`FormSheet`、
  `SystemThickMaterial`、`detent`；`DisclosureIndicator`、`pageSheet` 只在注释里出现；
  `radial` 只以字符串字面量 `@"radial"` 出现（`WBGlass.m:122`）。
- **本 VM 上无法验证的（真机视觉，需用户验看）**：弹窗背景是不是真和主背景一个颜色
  （浅色灰 / 深色纯黑）、深色纯黑弹窗的边缘还清不清楚（描边 0.15 + 顶部辉光 0.12
  够不够衬）、辉光/阴影是不是和 v8 一样没变。

## 第八轮（v8）：复刻 Muse 界面玻璃、浅深两色

改动范围：`app/WBGlass.h`、`app/WBGlass.m`（数值 + 注释：描边、辉光、光斑、
内阴影、本体渐变）。
未动：`app/WBStatusViewController.m`、`app/WBCreditDetail.m`（v6 对齐、五分区卡片、
分隔线、居中弹窗、17pt Tokens 都不动）、`go/`、`scripts/`、`app/Assets.car`、
`app/Assets.xcassets/`、`Info.plist`、遮罩（浅色 0.2 / 深色 0.35）、主界面背景
（深色纯黑 / 浅色 RGB 232,232,240）、所有数据与文案、所有行为。

### 用户的反馈（原话）与落点

> "弹窗的背景色要和图二一样，还有，你这个玻璃效果总觉得差点意思，下面的描边
> 是不是过宽了图三是muse的玻璃效果，图四也是，看顶部两个按键"

> "我觉得玻璃效果还需要整体调整"

> "就用你自己这界面上相同的效果，浅色深色都是——不是只参考 Muse 的玻璃，是
> 直接复刻 Muse 界面那个玻璃效果：浅色长得像图三、深色长得像图四，顶部两个按键
> （汉堡 ≡、邀请胶囊）就是标准。v8 的目标就是：Raccoon 的卡片/按钮/弹窗，
> 浅色像图三、深色像图四。按这个标准整体调"

- **弹窗背景色要和主界面（图二）一样** — ✅ 见 S1：填充本来就一样，差的是质感；
  整体调轻之后两边都是同一块柔和玻璃，不另开弹窗变体。
- **玻璃总觉得差点意思、要整体调整** — ✅ 见 S2：整套玻璃对照 Muse 参考整体调轻，
  不是只动一个数值。
- **下面的描边是不是过宽了** — ✅ 见 S3：核查成立，是 v7 的 12pt 底部内阴影读成的
  宽灰带；阴影收窄 + 描边变淡。
- **复刻 Muse 界面玻璃、浅深两色** — ✅ 见 S2 与下面的 Muse 参考实测采样：
  浅色像图三、深色像图四，顶部两个按键（汉堡 ≡、邀请胶囊）就是标准。

### Muse 参考实测采样（图三浅色 / 图四深色，PIL，1179×2556）

四张图一起看：`screenshot-v8-popup.png`（v7 弹窗 22:25）、`screenshot-v8-main.png`
（v7 主界面 22:26）、`ref-v8-muse-glass-light.png`（Muse 浅色）、
`ref-v8-muse-glass-dark.png`（Muse 深色）。

- **图三（Muse 浅色）**：汉堡圆钮与邀请胶囊本体 ~250–255（近纯白）、上下基本均匀，
  顶部和本体同亮——**没有强顶光**；周围背景 ~232–238（浅灰）；描边极细极淡、
  几乎看不见；按键与背景对比只有约 15–20 亮度级。键盘白键本体纯白 255、
  背景 ~238，是同款玻璃的另一个样本。
- **图四（Muse 深色）**：汉堡圆钮本体 ~59–79（0.23–0.31）、邀请胶囊 ~35–38
  （0.14–0.15）、键盘深灰键 ~68（0.27），上下基本均匀、**顶部不比本体亮**；
  周围背景近黑 ~3–5（聊天区）/ ~27–28（键盘区）；描边极细极淡；
  按键比背景亮约 30–40 亮度级。
- **对照结论**：Muse 的玻璃本体均匀（没有强顶部辉光）、没有底部灰带、描边极细极淡、
  整体轻盈不厚重。v7 的问题正好反过来：亮带顶 0.85 + 光斑 0.45 是一道很亮的顶光，
  12pt 底部内阴影是一条宽灰带，描边 0.12/0.25 也偏重。所以 v8 把整套往 Muse 的
  轻盈度上调，**控制中心参考（v7）仍然有效，但只定辉光形状**（16pt 亮带 + 28pt
  径向光斑），**Muse 定整体的轻盈度和描边粗细**。

### S1 弹窗背景色 = 主界面（图二）

- **实测（PIL，中心列 x=590）**：弹窗卡片本体 ~250–255（y=900–1780），主界面卡片
  本体 ~251–254（y=80–520）。两者亮度几乎一样（差 1–4 个亮度级）——**填充本来就
  是同一套**（v7 已统一，`WBGlass.m` 的 `applyHighlightColors` 只有一套分支，
  弹窗和主界面共用），所以 S1 **不另开弹窗变体**（v7"弹窗 = 主界面、一套玻璃"的方向不变）。
- **为什么真机上看还是不一样——差的是质感，不是亮度**：弹窗里 2 条数据条 + Tokens 行
  + 关闭按钮各带一套 v7 辉光（亮带顶 0.85 + 光斑 0.45），叠在遮罩变暗的主界面上，
  整张弹窗读成一块扁平的纯白板；主界面卡片在浅灰背景上、子元素少，读成柔和的玻璃。
  同一套填充，在遮罩后的暗底上和在浅灰底上，渲染出来的观感不一样。
- **改法**：不改填充、不改遮罩（浅 0.2 / 深 0.35 不动），靠 S2 整体变软解决——辉光调弱
  之后，弹窗的子元素不再顶成亮白板，弹窗和主界面都是同一块柔和玻璃，背景色自然一样。
  真机上是不是真一样，需要用户验看（见末尾"本 VM 上无法验证的"）。

### S2 玻璃整体调整（核心，复刻 Muse 界面玻璃）

全部在 `app/WBGlass.m` 的 `WBCardHighlightView`（`applyHighlightColors` +
`layoutSubviews`）与描边函数 `WBApplyGlassBorderColorForTrait`，`app/WBGlass.h` 只改注释：

| 部位 | v7 | v8 | 说明 |
|---|---|---|---|
| 本体渐变 alpha | 0.50 | **0.50（不动）** | 实测已和 Muse 本体亮度一致：浅 ~0.98、深 ~0.26，不动 |
| 本体渐变浅色底 | 0.96 | **0.97** | 渐变放平，往 Muse 的均匀靠 |
| 本体渐变深色 | 顶 0.52 / 底 0.46 | **顶 0.50 / 底 0.47** | 渐变放平，往 Muse 的均匀靠 |
| 顶部亮带（16pt 高，不变）浅色 | 顶 0.85 / 中 0.38 | **顶 0.35 / 中 0.15** | 大幅调弱，Muse 没有强顶光 |
| 顶部亮带（16pt 高，不变）深色 | 顶 0.40 / 中 0.16 | **顶 0.12 / 中 0.05** | 大幅调弱 |
| 顶部光斑（28pt 高，不变）浅色 | 0.45 | **0.18** | 大幅调弱 |
| 顶部光斑（28pt 高，不变）深色 | 0.25 | **0.06** | 大幅调弱 |
| 底部内阴影 | 12pt 高，浅黑 0.06 / 深黑 0.08 | **6pt 高，浅黑 0.02 / 深黑 0.03** | 见 S3 |
| 描边 alpha | 浅 separator 0.12 / 深白 0.25 | **浅 0.08 / 深 0.15** | Muse 级，极细极淡 |
| 描边宽度 | 1/scale | **1/scale（不动）** | 已是 1 物理像素，最细 |

- **叠加后顶缘**：浅约 0.97（v7 约 0.99）、深约 0.34（v7 约 0.56），中央叠加光斑后
  深约 0.38——是一道柔和的顶边、不是 v7 那道亮带。Muse 的按键顶部和本体同亮，
  v8 仍保留一道很弱的顶边（控制中心定形状），不追求完全抹平。
- **形状不变**：16pt 亮带 + 28pt 径向光斑（`type @"radial"` 字符串字面量）、
  辉光只第一行、阴影只末行、`layoutSubviews` 按尺寸重设 frame、trait 变化重取颜色——
  都是 v7 的机制，v8 只改数值与阴影高度。
- **本体 alpha 不动（0.50）的理由**：实测亮度已和 Muse 吻合——浅色卡片本体 ~0.98
  对 Muse 按键本体 ~0.98，深色本体有效 ~0.26 对 Muse 深灰键 ~0.27。再降 alpha
  会让卡片更透、更接近背景，反而拉不开层次；v8 的轻盈感来自辉光/阴影/描边调弱，
  不是本体更透。

### S3 下面的描边核查（用户假设成立）

- **用户问**："下面的描边是不是过宽了"。
- **实测（PIL，纵向剖面，x=590，5px 步进）**：
  - 主界面网关卡底部：y=500 是 252，逐 5px 递减——505:251、510:250、515:248、
    520:246、525:244、530:241、535:238、540:236、545:233（背景）。**一条约 40–50px
    的渐暗灰带**。
  - 弹窗卡底部：y=1780–1795 是 250，1800:248、1805:246、1810:244、1815:241、
    1820:240、1825:237、1830:235，再跳到遮罩后的 202。同样一条渐暗灰带。
  - 弹窗数据条底部：251 → 237（y=1400–1440），再跳回 252（条间间隙）。
  - 关闭按钮底部：254 → 231（y=1720–1770），再跳回 250。
  - 每张卡/条/按钮的底部都有这条灰带。
- **结论**：用户假设成立。**宽的不是 CALayer 描边**——`borderWidth` 已是 1/scale
  （1 物理像素，最小），在真机上不可能显粗。**宽的是 v7 的底部内阴影 `_bottomShadow`**
  （12pt 高 = 36px，加上圆角过渡，在浅色卡片底边读成一条约 40–50px 的灰带），
  视觉上就是一条过宽的底边描边。Muse 参考的底边极细，没有这条灰带。
- **改法**（`app/WBGlass.m`）：
  - `_bottomShadow` 高度 12pt → **6pt**（`layoutSubviews` 里 `_bottomShadow.frame`，
    `CGRectMake(0, h - 6.0, w, 6.0)`）。
  - 内阴影 alpha：浅黑 0.06 → **0.02**、深黑 0.08 → **0.03**（`applyHighlightColors`）。
  - 描边 alpha：浅 separator 0.12 → **0.08**、深白 0.25 → **0.15**
    （`WBApplyGlassBorderColorForTrait`）；`borderWidth` 仍是 1/scale，不动。

### v8 层级总览（从后到前，主界面 / 弹窗）

- 主界面：纯色背景 → 分区卡片玻璃（容器式挂法）→ 高光覆层（本体 alpha 0.50
  + 调弱的顶部辉光 + 6pt 底部内阴影）→ 文字；有箭头的行：自定义小箭头叠在
  contentView 尾端（margin 条里），在玻璃之上、文字之侧，不占布局空间。
- 弹窗：遮罩（黑 0.2 / 0.35，不变）→ 居中卡片玻璃（标准版，和主界面同一套）
  → 卡片内高光 → 数据条玻璃 + 各自的高光。

### v8 可调数值（用户看过效果后如需调，一句话）

- 本体 alpha：`WBGlass.m` 的 `applyHighlightColors`（当前深浅都是 0.50，不动）。
- 本体渐变：浅色顶纯白 / 底 0.97，深色顶 0.50 / 底 0.47（同上）。
- 顶部亮带：16pt 高；浅色顶 0.35 / 中 0.15，深色顶 0.12 / 中 0.05（同上）。
- 顶部光斑：28pt 高；浅色 0.18，深色 0.06（同上）；`type @"radial"`，
  startPoint (0.5, 0.0)、endPoint (0.5, 0.5)。
- 底部内阴影：6pt 高；浅色黑 0.02，深色黑 0.03（同上）。
- 描边（浅色 0.08 / 深色白 0.15）、遮罩（浅色 0.2 / 深色 0.35）、背景
  （深色纯黑 / 浅色 RGB 232,232,240）——描边 v8 已调，遮罩与背景没动。

### v8 验证（本机语法自检，2026-11-10）

- 环境：clang-18 18.1.3 在位；iPhoneOS16.5.sdk 在位（`~/workspace/cloudflared-ios-test/ios-sdks/`）。
- 桩头：`/tmp/wbg-stub/libwbgateway.h` 被系统清掉过一次，已按原样重建（6 个 WBG_* 声明：
  WBG_Start / WBG_Stop / WBG_Port / WBG_Uptime / WBG_LastError / WBG_SetLogFD），
  不在交付包内。
- 带桩头全量 8 个 `app/*.m`：**PASS=8 FAIL=0**。
- 不带桩头改动文件 `app/WBGlass.m`：**PASS=1 FAIL=0**（`WBGlass.h` 是头文件，随它一起过）。
- 禁用项 grep 零命中：`@available`、`kCACornerCurveContinuous`、`kCAGradientLayerRadial`、
  `kCAGradientLayerAxial`、`UISheetPresentationController`、`FormSheet`、
  `SystemThickMaterial`、`detent`；`DisclosureIndicator`、`pageSheet` 只在注释里出现；
  `radial` 只以字符串字面量 `@"radial"` 出现（`WBGlass.m:114`）。
- **本 VM 上无法验证的（真机视觉，需用户验看）**：弹窗背景是不是真和主界面一样、
  玻璃整体质感（浅色像图三、深色像图四）、底边粗细。

## 第七轮（v7）：弹窗 = 主界面卡片 + 高光按控制中心重做 + 玻璃变透

改动范围：`app/WBGlass.h`、`app/WBGlass.m`（高光覆层重做：本体 alpha 0.50、
顶部镜面辉光、底部内阴影；删除 v6 的 popup 变体）、`app/WBCreditDetail.m`
（弹窗三处改回标准玻璃容器）。
未动：`app/WBStatusViewController.m`（v6 对齐不动）、`go/`、`scripts/`、
`app/Assets.car`、`app/Assets.xcassets/`、`Info.plist`、五个分区卡片（圆角 18、
分隔线 1px 左缩进 16pt）、描边（浅色 0.12 / 深色白 0.25）、遮罩（浅色 0.2 /
深色 0.35）、弹窗形态（居中卡片）、17pt Tokens、主界面背景（深色纯黑 /
浅色 RGB 232,232,240）、所有数据与文案、所有行为。

### 用户的三条反馈（原话）与落点

> "我觉得浅色模式下这个弹窗还是不够优雅，应该和图二一样的效果，这样看起来
> 更好看，对比更好，不过，图二的高光效果还是不咋好，你看系统控制中心，我给你参考"

> "高光效果没有，不够透"

> "没有对比，就没有伤害，对吧"

- **浅色弹窗不够优雅，要和图二（主界面）一样的效果** — ✅ 见 S1：v6 的弹窗
  发灰（顶 0.89 / 底 0.83）删掉，弹窗和主界面共用同一套填充和高光。
- **高光效果没有、不够透** — ✅ 见 S2：1pt 高光线换成看得见的顶部镜面辉光，
  本体 alpha 0.85 → 0.50，玻璃真的透。
- **控制中心是标杆** — ✅ 见 S2 与深色采样：两张参考图一起看，
  `ref-v7-control-center.png`（灰壁纸，看辉光形状与通透）与
  `ref-v7-control-center-black.png`（纯黑壁纸，深色直接标杆，实测采样定数值）。

### S1 弹窗 = 主界面卡片（浅色）

- **问题**：v6 把弹窗改灰（顶 0.89 / 底 0.83）之后，真机截图（21:56）里弹窗
  还是一块平板灰板——高光看不见、一点不透，和遮罩后的主界面也拉不开层次。
  用户说不够优雅，要和主界面（图二）一样：白一点、利落一点，和遮罩后的
  主界面对比更好。
- **改法**：
  - `app/WBGlass.h` / `app/WBGlass.m`：删除 v6 的 popup 变体——
    `WBCardHighlightView` 的 `initWithCornerRadius:popup:` 与 `_popup`、
    `WBGlassEffectView` 的 `initWithEffect:cornerRadius:popup:`、
    `WBGlassViewPopup()`、`WBApplyGlassContainerPopup()`（与之共用的
    `WBApplyGlassContainerInternal` 也随之删掉，`WBApplyGlassContainer`
    恢复成单一实现）。弹窗不再有自己的颜色分支。
  - `app/WBCreditDetail.m`：三处改回标准容器——弹窗卡片
    （`WBApplyGlassContainer(card, 28, 0)`）、数据条
    （`cardWithContent` 里 `WBApplyGlassContainer(wrap, 16, 0)`）、
    关闭按钮（`WBApplyGlassContainer(wrap, 23, 0)`），和主界面卡片、
    底部按钮同一套玻璃与高光。
- **数值**：弹窗浅色 = 主界面浅色（本体顶纯白 → 底 0.96，alpha 0.50，
  再叠加 S2 的辉光）；深色 = 主界面深色（本体顶 0.52 → 底 0.46，
  alpha 0.50）。弹窗在遮罩后的主界面（约 0.73）上有效亮度约 0.87、
  顶缘亮到约 0.98，对比比 v6 的灰板（0.87 → 0.82）更好，又透出后面
  主界面的模糊。弹窗形态、布局、遮罩（浅色 0.2 / 深色 0.35）不动。

### S2 高光重做 + 玻璃变透（核心）

- **根因（v6 截图 21:56 核实）**：高光只是一条 1pt 的平直线（浅 0.9 /
  深 0.35），在真机上基本看不见；本体渐变 alpha 0.85 太重，下面的实时
  模糊只透进来 15%，卡片读成一块不透的平板——主界面是白板、弹窗是灰板，
  都不是玻璃。用户原话："高光效果没有，不够透"。
- **控制中心参考（两张图一起看）**：顶部一道柔和明亮的镜面辉光——最亮在
  顶部中央、向下和向两侧柔和衰减，不是硬线；本体半透明，背景的模糊清楚
  透进来；底部略暗、有一道微弱的内阴影把底边压住，整块有厚度；亮着的块
  （WiFi、锁定、亮度、音量）是白色，和深灰块拉开巨大对比。
- **改法**（`app/WBGlass.m` 的 `WBCardHighlightView`，三层都在这一个覆层里，
  挂在玻璃的 `contentView` 里，内容文字在它之上）：
  1. **本体纵向微渐变**（这层自己的 layer，`CAGradientLayer`）：alpha 从
     0.85 降到 **0.50**，实时模糊透进来一半。浅色顶纯白 → 底
     RGB(0.96,0.96,0.97)；深色顶 RGB(0.52) → 底 RGB(0.46)（提亮补偿，
     见下面深色采样）。浅色在 RGB(232,232,240) 底上有效亮度约 0.955 →
     0.935；深色在纯黑底上有效亮度 0.26 → 0.23。
  2. **顶部镜面辉光（两个子层）**：
     - 亮带 `_topGlow`：线性渐变，16pt 高、全宽，顶缘白高 alpha、向下柔和
       衰减到透明（三档：顶 / 中 / 0，locations [0, 0.5, 1.0]）。浅色顶白
       0.85、中 0.38；深色顶白 0.40、中 0.16。
     - 光斑 `_topHotspot`：径向渐变（`CAGradientLayer`，type 用字符串字面量
       `@"radial"`，和 cornerCurve 同款写法，绝不链接 QuartzCore 常量），
       frame 全宽 × 28pt、贴顶，startPoint (0.5, 0.0)、endPoint (0.5, 0.5)
       （半径 0.5 单位坐标：光斑在顶缘全宽铺开、向两侧衰减到透明，
       向下 14pt 衰减到透明，四边都没有硬切边）。浅色顶中白 0.45 → 透明；
       深色顶中白 0.25 → 透明。
     - 两层叠加：顶缘全宽都亮（浅约 0.99 / 深约 0.56）、顶部中央最亮
       （浅约 0.996 / 深约 0.67）。再也不是 1pt 发丝线。
  3. **底部内阴影 `_bottomShadow`**：线性渐变，12pt 高、全宽，黑 @0 →
     黑 @shadowAlpha（浅色 0.06 / 深色 0.08），底缘最暗、向上衰减到透明，
     把底边压住、有厚度。
  - 三个子层在 `layoutSubviews` 里按当前尺寸重设 frame（旋转/尺寸变化时跟上）；
    颜色是 `CGColor`（赋值即冻结），`applyHighlightColors` 在
    `traitCollectionDidChange:` / `didMoveToWindow` 里用当前 trait 重取——
    和 v2 的描边冻结、v3 的纹理冻结是同一个根因、同一套修法。
  - **显隐规则（沿用 v5 高光线的规则）**：顶部辉光（亮带 + 光斑）只画在分区
    卡片第一行（Single / Top），底部内阴影只画在末行（Single / Bottom），
    中间行两项都不画；单行卡片两项都有。`wb_applySectionCardPosition:radius:`
    里按 position 同时改两项（旧的 `wb_setTopHighlightHidden:` 已删，
    改为 `wb_setTopGlowHidden:bottomShadowHidden:`）。否则辉光会紧贴在分隔线
    下面、糊成双线，内阴影会出现在卡片中间。
- **描边不动**：仍是浅色 separator 0.12 / 深色白 0.25。v7 的可见度由辉光 +
  透明度提供，不用动描边。
- **背景不动**：深色纯黑 / 浅色 RGB(232,232,240)。v7 本体变透之后，卡片顶
  有效亮度约 0.955、和底只差约 0.045——卡片和背景的区分现在主要靠顶部辉光
  （顶缘亮到约 0.99）和底部内阴影，不靠本体和背景的亮度差。

### 深色数值怎么对着纯黑参考定的（实测采样）

用户补发的 `ref-v7-control-center-black.png` 是控制中心在纯黑壁纸下的效果，
我们 App 深色背景也是纯黑，卡片在纯黑上就该长成图里这样。用 Python（PIL）
对这张图实测采样（1179×2556；tile 是约 190pt 直径的圆，白色图标会污染中心列，
所以本体在偏离图标处取、顶缘用 2pt 步进纵向剖面量）：

- **深灰块本体约 0.25–0.28、上下基本均匀**：蓝牙 0.27、手电 0.24、计时 0.28、
  个人 0.24、铃铛 0.27、亮度/音量轨道 0.25。不是不透的死灰，是半透明深灰。
- **顶部亮边约 0.40–0.45**：计时 tile 顶缘下约 7px 处 0.39–0.43、约 13px 处
  0.45，约 16px 衰减回本体 0.27——是一道约 16pt 高的柔和亮带，不是硬线。
- **白色不是玻璃，别看白色**：白色是音量条和亮度条的填充（音量/亮度等级）和“开”状态的块（WiFi、锁定、深色切换），不是玻璃本体——玻璃只看深灰块本体（0.25–0.28）和顶部亮边（0.40–0.45）；白色约 0.98 只是填充/状态色，不作为玻璃数值。用户又补了一张 `ref-v7-control-center-black-muted.png`（音量静音）：音量条整条都是深灰、一点白色都没有——白色只是音量等级，静音就没了；这条就是最干净的玻璃样本（深灰本体 + 顶部亮边），v7 深色数值（本体 0.52/0.46、亮带 0.40/0.16）对的就是它。
- **背景近黑**：0.05–0.10（底部有一点淡淡的模糊，约 0.10–0.13）。

对照这个定 v7 深色（`WBGlass.m` 的 `applyHighlightColors` 深色分支）：

- 本体顶 0.52 / 底 0.46、alpha 0.50 → 纯黑底上有效亮度 0.26 → 0.23，
  和参考本体（0.25–0.28）一致；特意把底从第一稿的 0.40 提到 0.46、
  渐变放平——参考本体上下基本均匀，底不能比顶暗太多。
- 亮带顶白 0.40 / 中 0.16（第一稿是 0.50 / 0.22，太亮了，往下调到和参考
  一致）：7pt 深处约 0.40（非中央）和参考的 0.40–0.45 一致，中央有光斑
  叠加约 0.48；顶缘约 0.56（非中央）/ 0.67（中央），是最亮的一道边。
- 光斑顶中白 0.25（第一稿 0.30）：中央峰值温和，不抢亮带的风头。
- 内阴影底黑 0.08：底缘有效约 0.21，轻轻压住底边，不把整张卡片底拖黑。
- 浅色那张参考（`ref-v7-control-center.png`，灰壁纸）只看辉光形状与通透，
  不采数值——我们浅色是白卡片配浅灰底，和深灰 tile 不是一个量级；
  浅色辉光按任务书给的区间取（亮带顶 0.85 / 中 0.38、光斑 0.45），
  顶缘亮到约 0.99、中央约 0.996，在浅灰底上肉眼看得见。

### v7 层级总览（从后到前，主界面 / 弹窗）

- 主界面：纯色背景 → 分区卡片玻璃（容器式挂法）→ 高光覆层（本体 alpha 0.50
  + 顶部辉光 + 底部内阴影）→ 文字；有箭头的行：自定义小箭头叠在
  contentView 尾端（margin 条里），在玻璃之上、文字之侧，不占布局空间。
- 弹窗：遮罩（黑 0.2 / 0.35，不变）→ 居中卡片玻璃（标准版，和主界面同一套）
  → 卡片内高光 → 数据条玻璃 + 各自的高光。

### v7 可调数值（用户看过效果后如需调，一句话）

- 本体 alpha：`WBGlass.m` 的 `applyHighlightColors`（当前深浅都是 0.50）。
- 深色本体：顶 0.52 / 底 0.46（同上）；浅色本体：顶纯白 / 底 0.96（同上）。
- 顶部亮带：16pt 高；浅色顶 0.85 / 中 0.38，深色顶 0.40 / 中 0.16（同上）。
- 顶部光斑：28pt 高；浅色 0.45，深色 0.25（同上）；`type @"radial"`，
  startPoint (0.5, 0.0)、endPoint (0.5, 0.5)。
- 底部内阴影：12pt 高；浅色黑 0.06，深色黑 0.08（同上）。
- 描边（浅色 0.12 / 深色白 0.25）、遮罩（浅色 0.2 / 深色 0.35）、背景
  （深色纯黑 / 浅色 RGB 232,232,240）都没动，要调也是上面这几个先调。

## 第六轮（v6）：值右沿对齐 + 浅色弹窗改灰

改动范围：`app/WBGlass.h`、`app/WBGlass.m`（新增弹窗玻璃变体
`WBGlassViewPopup` / `WBApplyGlassContainerPopup`、值行对齐
`WBApplyValueRowAccessory`）、`app/WBStatusViewController.m`（三处系统
accessory 改 None、新增 `willDisplayCell` 挂自定义箭头）、
`app/WBCreditDetail.m`（弹窗卡片、数据条、关闭按钮三处改走 popup 变体）。
未动：`go/`、`scripts/`、`app/Assets.car`、`app/Assets.xcassets/`、`Info.plist`、
五个分区卡片（圆角 18、分隔线 1px 左缩进 16pt）、描边（浅色 0.12 / 深色白 0.25）、
遮罩（浅色 0.2 / 深色 0.35）、弹窗形态（居中卡片）、17pt Tokens、深色弹窗颜色、
主界面背景（深色纯黑 / 浅色 RGB 232,232,240）、所有数据与文案、所有行为。

### 用户的要求（原话）与落点

> "地址，今日和key要对齐，浅色模式下弹窗背景色要改，现在不明显，不能那样白"

- **地址、今日、API Key 的值要对齐** — ✅ 见 S1：有箭头的行向没箭头的行看齐，
  所有值收在最右边同一条线上。
- **浅色弹窗背景色改掉，不能那么白** — ✅ 见 S2：弹窗浅色改灰（顶 0.89 / 底 0.83），
  深色不动。

### S1 值右沿对齐（有箭头的向没箭头的看齐）

- **对齐方向（用户明确，重要）**：不是让没箭头的行往里收，而是让有箭头的行
  往外对齐——地址、API Key、今日三行（有箭头）的值，对齐到状态、端口两行
  （没箭头）的值所在的右边缘；所有值都收在最右边同一条线上，箭头不能把值
  往左顶。之前"给没箭头的行留箭头空位"的方向作废。
- **根因**：主界面各行是 `UITableViewCellStyleValue1`（左标签 + 右值），
  状态（`WBStatusViewController.m` 旧 :253）和端口（旧 :259）是
  `accessoryType = None`，地址（旧 :265）、API Key（旧 :271）和今日
  （section 2）是 `DisclosureIndicator`。系统箭头会占位：它把 `contentView`
  收窄（卡片右沿跟着参差、箭头伸出卡片外），又把 `detailTextLabel` 往左推，
  所以有箭头的行值收得更左，右沿对不上。v6 截图（21:25/21:26）里状态/端口
  的值顶到卡片右沿，地址/API Key/今日的值在箭头前就收住了，就是这个。
- **改法**：
  - `app/WBStatusViewController.m`：网关地址/API Key、今日三处
    `accessoryType` 一律改 `None`（`gatewayCellForRow` case 2/3、
    `buildCell` section 2）；`contentView` 全宽，卡片右沿对齐。
  - `app/WBGlass.h` / `app/WBGlass.m`：新增 `WBApplyValueRowAccessory(cell,
    showChevron)`——箭头是叠在 `contentView` 尾端的一个小 `UIImageView`
    （`chevron.right`，17pt semibold，`tertiaryLabelColor`，宽 10pt、高 16pt，
    右沿距 `contentView` 右沿 2pt，垂直居中），不占值标签的布局空间；
    值的右沿统一收在没箭头行现在的位置（默认 trailing margin，约 16pt），
    不额外内收。箭头按 tag（9003）找、只建一次，每次调用只改显隐
    （"gw" 四行共用一个 reuse id，同一颗 cell 在地址行和状态行之间复用时
    箭头跟着显隐走）。
  - `app/WBStatusViewController.m`：新增
    `tableView:willDisplayCell:forRowAtIndexPath:`，只对 0 网关（地址/API Key
    两行）和 2 今日积分（今日一行）调 `WBApplyValueRowAccessory`；1 保活、
    3 账号池本来就没箭头，4 日志没有值标签，都不用调。
  - 值太长时 `detailTextLabel` 在 margin 处自然截断（UILabel 默认
    truncatingTail），不会跑到箭头底下去；箭头落在 margin 条里（值右沿
    约在 -16pt 处），与值之间留约 4pt 空隙。
- **数值**：箭头宽 10pt、高 16pt，右沿距 contentView 右沿 2pt；值右沿
  = 默认 trailing margin（约 16pt），不改 margin、不额外内收。

### S2 浅色弹窗改灰（深色不动）

- **问题**：v6 截图（21:26）里浅色弹窗卡片、三条数据条、Tokens 行、关闭按钮
  全是近纯白（标准高光：顶纯白 → 底 0.96，alpha 0.85），整张弹窗读成一张
  白板，和遮罩后的主界面拉不开层次，顶部高光线在白底上也看不见。
- **改法**：
  - `app/WBGlass.h` / `app/WBGlass.m`：新增弹窗变体——`WBCardHighlightView`
    加 `initWithCornerRadius:popup:`（存 `_popup`）、`WBGlassEffectView` 加
    `initWithEffect:cornerRadius:popup:`、`WBGlassViewPopup()` 工厂、
    `WBApplyGlassContainerPopup()`（与 `WBApplyGlassContainer` 共用一份
    内部实现，只差玻璃是不是 popup 变体）。`applyHighlightColors` 里
    `_popup` 只改浅色：渐变顶 RGB(0.89,0.89,0.91) → 底 RGB(0.83,0.83,0.87)，
    alpha 0.85，高光线白 0.9 不变；深色和标准一致（顶 0.30 / 底 0.24，
    线 0.35），不动。
  - `app/WBCreditDetail.m`：三处改走 popup 变体——弹窗卡片
    （`WBApplyGlassContainerPopup(card, 28, 0)`）、数据条
    （`cardWithContent` 里 `WBApplyGlassContainerPopup(wrap, 16, 0)`）、
    关闭按钮（`WBApplyGlassContainerPopup(wrap, 23, 0)`），三处一致。
- **数值与理由**：弹窗浅色顶 0.89 / 底 0.83，alpha 0.85，有效亮度约 0.87 →
  0.82——明显是浅灰卡片、不是白板；白高光线（0.9）在灰底上衬得出来；
  又比遮罩后的主界面（约 0.73）亮一截，不会糊回去。只改浅色填充，
  弹窗形状、布局、遮罩（浅色 0.2 / 深色 0.35）、深色颜色一概不动。
- **可调**：弹窗浅色顶/底（`WBGlass.m` 的 `applyHighlightColors` 里
  `_popup` 分支）、箭头尺寸与右沿（`WBApplyValueRowAccessory`）。

### v6 层级总览（从后到前，主界面 / 弹窗）

- 主界面：纯色背景 → 分区卡片玻璃（容器式挂法）→ 高光覆层 → 文字；
  有箭头的行：自定义小箭头叠在 contentView 尾端（margin 条里），
  在玻璃之上、文字之侧，不占布局空间。
- 弹窗：遮罩（黑 0.2 / 0.35，不变）→ 居中卡片玻璃（popup 变体）→
  卡片内高光 → 数据条玻璃（popup 变体）+ 各自高光。

## 第五轮（v5）：一大类一张高光背景卡 + 行间分隔线 + 对比度拉开

改动范围：`app/WBGlass.h`、`app/WBGlass.m`（新增分区卡片 `WBApplySectionCard` +
`WBSectionCardPosition`；深色卡片提亮、浅色背景加深；删除走 `backgroundView` 的
`WBApplyGlassCard`）、`app/WBStatusViewController.m`（五个分区都改走分区卡片）。
未动：`app/WBCreditDetail.m`（弹窗已带高光）、`go/`、`scripts/`、`app/Assets.car`、
`app/Assets.xcassets/`、`Info.plist`、描边（浅色 0.12 / 深色白 0.25）、
遮罩（浅色 0.2 / 深色 0.35）、弹窗形态（居中卡片）、17pt Tokens。

### 用户的要求（原话）与落点

> "漂亮！但是，网关，端口，地址，key，静音音频，帐号池下面那个显示暂无帐号数据，
> 也要加上高光背景条，大小由你定，一个大类做一个背景，加上高光，中间用分隔线分开"

> "网关是一个大类，保活算一个，今日积分一个，帐号池一个，日志"

- **网关（状态/端口/地址/API Key 四行）一张卡** — ✅ section 0 四行拼成一张连续卡。
- **保活（静音音频）一张卡** — ✅ section 1 单行，四角都圆。
- **今日积分（今日）一张卡** — ✅ section 2 单行，四角都圆。
- **账号池（暂无账号数据）一张卡** — ✅ section 3：没账号时"暂无账号数据"那行一张卡；
  有账号时每账号一行、拼成一张卡（同一套逻辑，行数变了位置自动重算）。
- **日志（日志块）一张卡** — ✅ section 4 整块日志一张卡（220 高，圆角 18）。
- **大小由我定** — 圆角 18（和 v2/v3 的 cell 卡片一致）、分隔线 1px 发丝线、
  左缩进 16pt、右贴卡片边；行高不动（自动尺寸）。

### v4 的 cell 卡片为什么没显示（诊断：布局 + 颜色，两件事都有份）

v5 的三张截图（20:58）里主界面各行是裸文本、一点卡片都没有，但同一版上
底部两个按钮和弹窗里的数据条都正常带高光。用户判断"还是颜色的问题——卡片
颜色和背景颜色是一致的"，这个判断按代码核过之后，一半对、一半要补：

**颜色（用户说的，核实：浅色是真问题，深色不是）** — 浅色卡片是白 → 0.96/0.96/0.97、
alpha 0.85，叠在浅灰底 RGB(242,241,246)≈0.95 上，有效亮度约 0.99/0.96，
和背景几乎一个颜色——就算高光画出来了，浅色下也基本看不见。所以浅色
看不见效果，颜色是首要原因。深色则反过来：v4 卡片顶 0.21 / 底 0.15、
alpha 0.85，有效亮度约 0.18/0.13，纯黑底上应该一眼看出来；截图里深色
却是纯黑、一点卡片都没有——所以深色看不见效果，颜色解释不了，一定还有
布局/渲染层面的问题。

**布局（代码核查）** — v4 的 cell 是走 `cell.backgroundView` 挂玻璃
（`WBStatusViewController.m` 旧 `cellForRowAtIndexPath` → `WBGlass.m` 的
`WBApplyGlassCard`），按钮/弹窗是走容器式挂法（`WBApplyGlassContainer`，
玻璃挂在宿主的子视图上）。两条路的区别只有挂法。玻璃视图本身建出来时
`translatesAutoresizingMaskIntoConstraints = NO`（`WBGlassEffectView.init`），
高光覆层是纯 Auto Layout 约束、挂在玻璃的 `contentView` 里——容器式挂法
用四条边约束把玻璃钉死，高光有确定的尺寸、能画出来；`backgroundView`
那条路 cell 是按 frame 摆的，玻璃拿不到约束驱动的尺寸，高光覆层解析成
零尺寸、画不出来，只剩实时模糊——而纯色背景的模糊还是纯色，等于没画。
所以 v5 把五个分区的卡片全改成容器式：玻璃挂在 `cell.contentView` 里的
容器上，和按钮/弹窗同一条已验证能显示的路，旧的 `backgroundView` 玻璃
先拆掉、不留双层；`WBApplyGlassCard` 本轮已删除，不要再把玻璃挂到
`backgroundView` 上。说明一句：这台云电脑没有 iOS 设备/模拟器，上面这段
布局机制是按代码推断的（不是真机实测），但 v5 不依赖这个推断——新路和
按钮/弹窗同一条已验证的路，就算推断有出入，卡片也该显示出来；再加下面
的对比度，两件事都做了。

### S1 分区卡片（一大类一张卡）

- 文件：`app/WBGlass.h` / `app/WBGlass.m`（新增 `WBSectionCardPosition` +
  `WBApplySectionCard`）、`app/WBStatusViewController.m`（`cellForRowAtIndexPath`
  里五个分区都改调它）。
- 哪里 / 怎么改：
  - 每行在 `contentView` 里挂一个容器（tag 9001，贴四条边、插在最底层，
    文字标签在上面），容器里挂一层 `WBGlassEffectView`（玻璃 + 高光覆层，
    和 v4 同一套）。
  - 圆角按行在分区里的位置只圆外侧两角：首行只圆上两角、末行只圆下两角、
    中间行四角都不圆、单行分区四角都圆——各段上下贴合，拼成一张连续的卡。
    玻璃层与高光覆层的 `maskedCorners` 一起改（`WBGlassEffectView` 新增
    `wb_applySectionCardPosition:radius:`），否则高光覆层的圆角（创建时四角 18）
    与玻璃的方形角对不上，接缝处会露馅。
  - 顶部高光线只有卡片第一行画（Single / Top），中间/末行不画
    （`WBCardHighlightView` 新增 `wb_setTopHighlightHidden:`）——否则高光线会
    紧贴在上一行的分隔线下面，两条线糊成一条粗线，卡片也读不成一张整卡。
  - 分隔线（tag 9002）：行底一条 1px 发丝线（`1/UIScreen.mainScreen.scale`），
    颜色就是系统 `separatorColor`，左缩进 16pt、右贴卡片边；末行不要线。
    位置与显隐每次调用都重设——cell 在分区内复用（"gw" 四行共用一个 reuse id，
    今天的首行明天可能复用成末行），不依赖创建时的状态。
  - 分隔线是按位置通用的，不写死行数：`cellForRowAtIndexPath` 里行数每次调用
    都从 `numberOfRowsInSection:` 现取（`indexPath.row < rows - 1` 才画线），
    账号池以后加进多个账号行时，每两个账号之间自动有分隔线——现在只有
    "暂无账号数据"一行所以没线，加了账号就有了，不用再改代码。
- 为什么不用 `tableView` 的系统分隔线：`separatorStyle` 之前就设成了 None
  （v2 起），系统线画在卡片外面、会被玻璃盖住；自己在行底画一条，位置、
  颜色、显隐都可控，复用也不怕。
- 已知的小取舍：纵向微渐变是每行一段（上亮下暗在每行内走一遍），不是整张卡
  一遍到底——行与行之间亮度会有一个小台阶（深色 0.24 → 0.30），正好落在分隔线
  的位置，读起来是分隔线的一部分，不另做整卡渐变（那要跨 cell 拼图层，复杂
  度与复用风险都大得多）。

### S2 对比度拉开（用户判断：卡片色和背景色太接近）

- 文件：`app/WBGlass.m`（`WBCardHighlightView.applyHighlightColors` +
  `WBBackgroundColor`）。
- 深色卡片提亮：渐变顶 0.21 → **0.30**、底 0.15 → **0.24**（alpha 仍 0.85，
  有效亮度约 0.26/0.20），顶部高光线白 0.25 → **0.35**。v4 的 0.21/0.15 已比
  参考图采样（0.13）提过，但 v5 截图里深色卡片在纯黑底上还是看不出来，
  再提一档，纯黑底上必须一眼看出来。
- 浅色背景加深：RGB(242,241,246) → **RGB(232,232,240)**。选的是加深背景
  而不是加浓卡片——卡片仍是 0.85 的半透明，玻璃的通透和模糊保住了；
  加深之后卡片顶（有效约 0.99）和底拉开约 0.08 的差距，卡片浮得出来。
  浅色卡片本身没动（顶纯白 / 底 0.96、线 0.9）。
- 深色背景仍是纯黑，描边（浅色 0.12 / 深色白 0.25）、遮罩（浅色 0.2 /
  深色 0.35）都没动。

### v5 层级总览（从后到前，主界面五个分区）

1. `tableView.backgroundColor` = WBBackgroundColor()（深色纯黑 / 浅色 RGB(232,232,240)，v5 加深）。
2. 每行 `contentView` 里的容器 → 玻璃（UIGlassEffect / SystemMaterial 回退）。
3. 玻璃 contentView 里的高光覆层（纵向微渐变 + 顶部 1pt 高光线，只第一行有线）。
4. 行底分隔线（末行除外）。
5. 内容文字 / chevron。

### v5 可调数值（用户看过效果后如需调，一句话）

- 卡片圆角：`WBApplySectionCard` 里传的 18（`WBGlass.m`）。
- 分隔线左缩进：同上（当前 16pt）；颜色：`separatorColor`。
- 深色卡片渐变：顶 0.30 / 底 0.24、alpha 0.85；高光线深色 0.35（`WBGlass.m` 的
  `applyHighlightColors`）。
- 浅色背景：RGB(232,232,240)（`WBGlass.m` 的 `WBBackgroundColor`）。

---

## 第四轮（v4）：纯色背景 + 卡片高光（按参考图）

改动范围：`app/WBGlass.h`、`app/WBGlass.m`（高光覆层 + 纯色背景，移除 v3 渐变纹理）、
`app/WBStatusViewController.m`（铺纯色背景 + trait 变化时重设）。
未动：`app/WBCreditDetail.m`（弹窗遮罩仍是浅色 0.2 / 深色 0.35，弹窗卡片、数据条、
Tokens 行、关闭按钮都走 `WBApplyGlassContainer`，高光自动带上，无需逐处改）、
`go/`、`scripts/`、`app/Assets.car`、`app/Assets.xcassets/`、`Info.plist`、
v2 的弹窗形态（居中卡片）、17pt Tokens、玻璃关闭按钮、描边 0.12、SystemMaterial 回退。

### 用户的三条要求（原话）与落点

1. **深色模式用纯黑背景，卡片不能用纯黑** — ✅ 背景纯黑（`WBBackgroundColor` 深色分支，
   `app/WBGlass.m`）；卡片是深灰渐变（顶 0.21 / 底 0.15）+ 顶部高光线，明确高于纯黑。
2. **浅色模式下背景不能用纯白** — ✅ 背景是参考图采样的浅灰 RGB(242,241,246)
   = (0.95, 0.94, 0.96)，不是纯白（`WBBackgroundColor` 浅色分支）。
3. **卡片按图一的效果，所有卡片和按键都有这种高光效果** — ✅ 新增
   `WBCardHighlightView`（纵向微渐变 + 顶部 1pt 高光线）， built into
   `WBGlassEffectView` 的 `contentView`，所有铺玻璃的地方自动带上：
   主界面各分区 cell（含日志卡片）、底部启动/停止按钮、弹窗卡片、弹窗三条数据条、
   Tokens 行、关闭按钮。

### 参考图采样（实测值）

用 Python（PIL）对两张参考图采样：

- 浅色图：背景 RGB(242,241,246) = (0.95, 0.95, 0.96)，带一点冷紫调，不是纯白；
  胶囊本体 RGB(250,250,252) ≈ 0.98，顶缘纯白 1.00。
- 深色图：背景 RGB(0,0,0) 纯黑；胶囊本体 RGB(32,32,32) ≈ 0.13，顶缘 0.15。

实际取值与采样值的关系：浅色背景直接用采样值 RGB(242,241,246)；
浅色卡片渐变顶纯白、底 RGB(0.96,0.96,0.97)，与采样（本体 0.98、顶缘 1.00）一致。
深色卡片渐变顶 0.21 / 底 0.15，比采样值（本体 0.13）略提——0.13 在 OLED 上离纯黑
太近，真机上容易读成黑块；按任务书"深色卡片面 RGB 0.16–0.20"的要求往上提了一点，
保证在纯黑背景上明确高于纯黑。

### v3 渐变背景纹理已移除（为什么）

- 删了 `WBBackgroundTextureView`（对角线 CAGradientLayer）与
  `WBApplyBackgroundTexture`（`app/WBGlass.h/.m`），`WBStatusViewController.m`
  的 viewDidLoad 改调 `WBApplyBackground`。
- 为什么：v3 的思路是"背景给玻璃一点可模糊的东西"，对比度由背景纹理提供；
  用户 v4 明确改方向为平坦背景（深色纯黑、浅色浅灰），对比度改由卡片自己的
  高光 + 底色提供。深色下对角线渐变的终点是深蓝灰 RGB(0.14,0.16,0.23)，
  与"纯黑背景"直接矛盾，必须拿掉，不能留着。

### S1 纯色背景（深色纯黑 / 浅色浅灰）

- 文件：`app/WBGlass.h` / `app/WBGlass.m`（新增 `WBBackgroundColor()` +
  `WBApplyBackground`），`app/WBStatusViewController.m`（viewDidLoad 调用 +
  新增 `traitCollectionDidChange:` 重设）。
- 哪里 / 怎么改：
  - `WBBackgroundColor()` 返回动态色（`colorWithDynamicProvider:`）：深色分支
    `[UIColor blackColor]`（纯黑）；浅色分支 RGB(242,241,246)。
  - `WBApplyBackground(tableView)`：先清掉 `backgroundView`（v3 残留的渐变纹理），
    再把 `backgroundColor` 设为 `WBBackgroundColor()`。重复调用安全。
  - `WBStatusViewController.viewDidLoad` 里原来两行
    （`backgroundColor = systemGroupedBackgroundColor` +
    `WBApplyBackgroundTexture`）改成一行 `WBApplyBackground(self.tableView)`。
    （UITableViewController 的 `self.view` 就是 `self.tableView`，一次赋值即覆盖。）
  - `WBStatusViewController` 新增 `traitCollectionDidChange:`：显式重调
    `WBApplyBackground(self.tableView)`。动态色本身会随 trait 自动解析，
    这里重设一次是双保险，与玻璃描边/高光的重取机制一致。
    玻璃描边与卡片高光由 `WBGlassEffectView` / `WBCardHighlightView`
    自己重取，不用这里管。
- 为什么：浅色背景用纯白时，近白的卡片和背景糊成一片，卡片没有边界；
  浅灰背景让白卡片浮出来。深色背景用纯黑时，深灰卡片 + 顶部高光才衬得出来；
  背景不是纯黑的话，卡片的深灰底色和背景的深灰会混在一起。

### S2 卡片底色（深色不是纯黑）

- 文件：`app/WBGlass.m`（`WBCardHighlightView` 的 `applyHighlightColors`）。
- 改动：卡片表面由高光覆层的纵向渐变提供底色——深色顶 RGB(0.21,0.21,0.21)、
  底 RGB(0.15,0.15,0.15)，alpha 0.85；浅色顶纯白、底 RGB(0.96,0.96,0.97)，
  alpha 0.85。
- 为什么：深色下背景是纯黑，纯黑的实时模糊还是纯黑，玻璃本身糊不出任何表面，
  卡片的可见表面只能靠覆层自己的底色。0.85 的 alpha 不是完全不透明，
  下面的实时模糊仍透进来约 15%，玻璃没有被完全盖死；弹窗卡片后面是主界面，
  模糊仍能透一点进来。卡片中部有效亮度约 0.17，落在任务书给的 0.16–0.20 区间，
  明确高于纯黑。

### S3 高光效果（所有卡片和按键）

- 文件：`app/WBGlass.h` / `app/WBGlass.m`（新增 `WBCardHighlightView` 类；
  `WBGlassEffectView` 的 `initWithEffect:cornerRadius:` 里挂进 `contentView`）。
- 怎么做的（层级，从后到前）：
  1. 玻璃本身（UIGlassEffect 默认 / SystemMaterial 回退）——实时模糊，仍在最下面。
  2. 高光覆层 `WBCardHighlightView`（挂在玻璃的 `contentView` 里，`userInteractionEnabled = NO`，
     `clipsToBounds = YES`，圆角与卡片相同）：
     - 它的 layer 是 `CAGradientLayer`，纵向（startPoint (0.5,0) → endPoint (0.5,1)），
       上亮下暗、低对比；
     - 顶部一条 1pt 白色高光线（`CALayer` 子层，贴顶内沿，`layoutSubviews` 里按
       当前宽度重设 frame，圆角裁剪由 `clipsToBounds` 保证）：浅色白 alpha 0.9，
       深色白 alpha 0.25。
  3. 宿主的内容（cell 的 label、按钮文字）在玻璃之上，不会被高光盖住。
- 为什么挂在玻璃的 `contentView` 里：`contentView` 是 UIVisualEffectView 官方放
  内容的地方，高光在模糊之上、内容之下；所有铺玻璃的入口
  （`WBGlassView` / `WBApplyGlassCard` / `WBApplyGlassContainer`）共用这一个
  `WBGlassEffectView`，高光一次挂上、处处生效，不用在每个调用点重复写。
  覆盖面：主界面 5 个分区的 cell（含日志卡片）、底部启动/停止按钮（startWrap/stopWrap）、
  弹窗卡片（圆角 28）、弹窗三条数据条（圆角 16）、Tokens 行、关闭按钮（圆角 23）。
- trait 跟随：高光颜色是 `CGColor`（赋值即冻结），`WBCardHighlightView` 在
  `traitCollectionDidChange:` 和 `didMoveToWindow` 里调用 `applyHighlightColors`，
  用当前 trait 重新解析再赋值——和 v2 的描边冻结、v3 的纹理冻结是同一个根因、
  同一套修法。`layoutSubviews` 里重设高光线的 frame（旋转/尺寸变化时跟上）。
- v2 禁令说明：v2 禁的是"用渐变在卡片上伪造玻璃"，那条禁令已被用户
  "按图一效果，所有卡片和按键都有这种高光"的明确要求取代——卡片上的纵向微渐变
  + 顶部高光线现在是明确要求的装饰，不是伪造玻璃；UIGlassEffect / SystemMaterial
  的实时模糊仍在下面。代码里 `CAGradientLayer` 只出现在 `WBCardHighlightView`
  这一处，grep 可验。
- 描边不变：仍是 v2/v3 的值（浅色 separator 0.12、深色白 0.25），与高光线是两回事：
  描边是卡片边缘的一圈细线，高光线只在顶部内沿，参考图里两者都有。

### v4 层级总览（从后到前）

1. `tableView.backgroundColor` = WBBackgroundColor()（深色纯黑 / 浅色浅灰），无 backgroundView。
2. cell / footer 的玻璃（WBGlassEffectView，一层官方玻璃，模糊纯色背景）。
3. 玻璃 contentView 里的高光覆层（纵向微渐变 + 顶部 1pt 高光线）。
4. 内容文字 / 按钮。
5. 弹窗：dim（黑 0.2 / 0.35，不变）→ 居中卡片玻璃 → 卡片内高光覆层 → 卡片内数据条玻璃 + 各自的高光。

### v4 可调数值（用户看过效果后如需调，一句话）

- 背景浅灰：`WBGlass.m` 的 `WBBackgroundColor`（当前 RGB(242,241,246)）。
- 深色卡片渐变：`applyHighlightColors` 深色分支（当前顶 0.21 / 底 0.15，alpha 0.85）。
- 浅色卡片渐变：同上浅色分支（当前顶纯白 / 底 0.96，alpha 0.85）。
- 顶部高光线 alpha：同上（当前浅色 0.9 / 深色 0.25）。
- 深色描边 alpha：`WBApplyGlassBorderColorForTrait`（当前白 0.25）。

---

## 第三轮（v3）：背景纹理 + 深色验收 + 遮罩减淡

改动范围：`app/WBGlass.h`、`app/WBGlass.m`（背景纹理视图 + 描边深色加强）、
`app/WBStatusViewController.m`（铺背景纹理）、`app/WBCreditDetail.m`（遮罩减淡）。
未动：`go/`、`scripts/`、`app/Assets.car`、`app/Assets.xcassets/`、`Info.plist`、
v2 的弹窗形态（居中卡片）、17pt Tokens、玻璃关闭按钮、描边 0.12、SystemMaterial 回退。

### R1 窗口背景纹理（给玻璃一点可模糊的东西）

- 文件：`app/WBGlass.h` / `app/WBGlass.m`（新增 `WBBackgroundTextureView` +
  `WBApplyBackgroundTexture`），`app/WBStatusViewController.m`（viewDidLoad 里调用一次）。
- 哪里 / 怎么改：
  - 新增 `WBBackgroundTextureView`（UIView 子类，`+layerClass` 返回 `CAGradientLayer`）：
    对角线渐变（startPoint (0,0) → endPoint (1,1)，左上 → 右下），
    起点 `systemGroupedBackgroundColor`，终点低对比的对比色（浅色淡冷调
    RGB(0.82, 0.86, 0.94)，深色微亮深蓝灰 RGB(0.14, 0.16, 0.23)，
    都是 `colorWithDynamicProvider:` / 动态解析）。
  - `WBApplyBackgroundTexture(tableView)` 把纹理视图设为 `tableView.backgroundView`，
    在 `WBStatusViewController.viewDidLoad` 里 `backgroundColor` 赋值后调用一次。
    表格的 `backgroundColor`（systemGroupedBackgroundColor）不改。
  - 层级（从后到前）：`tableView.backgroundColor`（systemGroupedBackground，
    只在滚动到头/回弹的边缘露出来）→ `backgroundView`（对角线渐变，固定不动）→
    cell 的玻璃 `backgroundView`（UIGlassEffect / SystemMaterial，模糊渐变）→
    内容文字。渐变在 cell 之间的空隙里直接可见，在卡片里被模糊后可见。
    因为渐变起点就是 systemGroupedBackground，滚动到头露出的底色与渐变起点无缝衔接。
- 为什么：玻璃的本质是"模糊后面的东西"。背景是一块均匀纯色时，
  玻璃再怎么模糊也糊不出任何变化——浅色下卡片就是白板，深色下就是深灰板。
  铺一层低对比的对角线明暗纹理后，玻璃有了可模糊的亮度/色调变化，
  卡片边缘的高光和内部的模糊层次才看得见，"看起来像原生"的必要条件就有了。
  对比度刻意压低（淡冷调 / 微亮深蓝灰），不抢内容，只给模糊提供素材。
- CAGradientLayer 说明：v2 禁的是"用渐变在卡片上伪造玻璃"，那条禁令仍然有效；
  这里的渐变只做窗口背景（tableView.backgroundView），绝不上卡片、
  绝不盖在玻璃上面。卡片的玻璃仍然是官方 UIGlassEffect / SystemMaterial。
  代码里 `CAGradientLayer` 只出现在 `WBBackgroundTextureView` 这一处，
  grep 可验。

### R2 深色模式单独验收（纹理 + 描边随 trait 重取，深色高光可见）

- 文件：`app/WBGlass.h` / `app/WBGlass.m`。
- 改动：
  - 纹理重取：`WBBackgroundTextureView` 在 `traitCollectionDidChange:` 和
    `didMoveToWindow` 里调用 `applyGradientColors`，用当前 trait 重新解析
    两端颜色再赋给 `layer.colors`（CGColor 赋值即冻结，不重设的话深色下
    渐变永远是浅色那次解析出的颜色——和 v2 的描边冻结是同一个根因）。
  - 描边重取 + 深色加强：`WBApplyGlassBorderColor` 改为
    `WBApplyGlassBorderColorForTrait(layer, trait)`——浅色仍是 separator 0.12，
    深色改为白 0.25。原因是 separator 在深色下解析出来太淡，压不住纯黑背景，
    描边（即高光）会看不见；深色下白 0.25 是一道清晰但不刺眼的边缘高光。
    `WBGlassEffectView` 的 `traitCollectionDidChange:` / `didMoveToWindow` /
    初始化都改传当前 trait。
  - 其余深色路径不变：回退仍是 SystemMaterial（v2 已修，不再是近乎纯黑的
    ThickMaterial），弹窗底色仍是 clearColor（v2 已修）。
- 深色验收（用户真机）：切深色后，卡片里能看到渐变被模糊后的明暗层次，
  边缘有一圈可见的高光（不是纯黑实心块）；再切回浅色，纹理与描边都应
  跟着变回来，无需杀进程重进。

### R3 弹窗遮罩减淡（卡片后面是主界面本身）

- 文件：`app/WBCreditDetail.m` 的 `viewDidLoad`（遮罩 `dim`）。
- 改动：遮罩 alpha 浅色 0.35 → 0.2，深色 0.5 → 0.35（同降 0.15，
  深色仍比浅色多一点遮挡）。`colorWithDynamicProvider:` 的结构不变，
  只改两个数值。
- 为什么：卡片后面是主界面本身（透出来看），不是一张黑布。遮罩压太黑时，
  主界面被压成一片死灰，卡片玻璃后面没东西可透、糊不出层次，
  卡片读起来就是一张白板。减淡后主界面的纹理和卡片都透进来，
  玻璃的层次（背景纹理 → 遮罩 → 卡片玻璃 → 数据条玻璃）才分得开。

### v3 层级总览（从后到前）

1. `tableView.backgroundColor` = systemGroupedBackground（只在滚动边缘露出来）。
2. `tableView.backgroundView` = WBBackgroundTextureView（对角线渐变，固定不动）。
3. cell / footer 的玻璃（WBGlassEffectView，一层官方玻璃，模糊渐变）。
4. 弹窗：dim（黑 0.2 / 0.35）→ 居中卡片玻璃 → 卡片内数据条玻璃。

---

## 第二轮（v2）：弹窗重做 + 深色模式

改动范围：`app/WBGlass.h`、`app/WBGlass.m`、`app/WBCreditDetail.m` 三个文件。
未动：`app/WBStatusViewController.m`（主界面已合规，玻璃修复都在 `WBGlass.m` 里）、
`go/`、`scripts/`、`app/Assets.car`、`app/Assets.xcassets/`、`Info.plist`。

## T1 弹窗形态改为居中卡片

- 文件：`app/WBCreditDetail.m`
- 哪里 / 怎么改：
  - `+detailWithData:` 里加 `modalPresentationStyle = UIModalPresentationOverFullScreen`、
    `modalTransitionStyle = UIModalTransitionStyleCrossDissolve`。在这里设，
    任何 presenter（当前是 `WBStatusViewController` 的 section 2）弹起的都是同一张居中卡片，
    不用改 presenter。
  - `viewDidLoad` 里 `self.view.backgroundColor` 改为 `clearColor`（不再是不透明底色）。
  - 新增全屏遮罩 `dim`：黑 + 动态 alpha（浅色 0.35 / 深色 0.5，
    `colorWithDynamicProvider:` 按 `trait.userInterfaceStyle` 取值），
    遮罩上挂 `UITapGestureRecognizer`，点遮罩关闭。
  - 新增居中卡片容器 `card`：`centerXAnchor` / `centerYAnchor` 约到安全区中心，
    宽 = 屏宽 - 48（`widthAnchor = view.widthAnchor - 48`），高由内容自适应
    （UIStackView intrinsic），另加 `height ≤ 屏高 70%` 上限；圆角 28、
    `layer.cornerCurve = (CALayerCornerCurve)@"continuous"`、`clipsToBounds = YES`；
    容器自身通过 `WBApplyGlassContainer(card, 28, 0)` 挂一层玻璃。
  - 内容 `root` 栈放在卡片内，四边留 20pt 边距；标题 + 更新时间收进一个小栈（间距 4），
    其余间距 10。
- 为什么：pageSheet 是系统从底部滑上来的整页形态，内容只占上半屏、下面留白大；
  OverFullScreen + CrossDissolve 只有淡入淡出、没有位移，卡片悬在屏幕正中，
  上下都留背景，符合"卡片放在正中间"的自检标准。卡片是普通 UIView
  （`userInteractionEnabled` 默认 YES），点内部不透到遮罩；点遮罩才关闭。

## T2 弹窗背景条

- 文件：`app/WBCreditDetail.m` 的 `cardWithContent:`，以及 `viewDidLoad` 的 `root` 栈。
- 改动：圆角 20 → 16，内边距 16/14 → 14/12；`root.spacing` 18 → 10（条与条之间 10pt）。
  三组数据各一块独立玻璃条，玻璃上不叠任何色块——没加那层可选的 0.06 叠色，
  保持纯玻璃，与主界面卡片一致。
- 为什么：16 圆角 + 14/12 内边距更贴合弹窗卡片的尺度（28 圆角的大卡片里套 16 的小条，
  层级分明）；10pt 间距把三条分开又不浪费空间；纯玻璃让模糊本身成为质感，
  叠色块反而会把玻璃盖住。

## T3 Tokens 行对齐

- 文件：`app/WBCreditDetail.m` 的 `tokenBlock`。
- 改动：数值字体 24pt → `monospacedDigitSystemFontOfSize:17 weight:UIFontWeightSemibold`；
  标签显式左对齐（`NSTextAlignmentLeft`）；`UIStackView` 的 `alignment`
  从 `FirstBaseline` 改为 `Center`（垂直居中）。
- 为什么：24pt 单独放大让数值比其它卡片大一圈、视觉上不居中；
  FirstBaseline 会让标签和数值的基线对齐，字号不同时产生偏移感。
  17pt 与主界面卡片数值一致，Center 对齐让两者垂直居中。

## T4 关闭按钮玻璃

- 文件：`app/WBCreditDetail.m` 的 `closeButton`（返回类型由 `UIButton *` 改为 `UIView *`）。
- 改动：不再是纯文字 `UIButtonTypeSystem`；改成玻璃胶囊：外层 `wrap` 高 44、
  `WBApplyGlassContainer(wrap, 23, 0)`（一层玻璃），内层按钮撑满整个 `wrap`，
  文字 17pt semibold、`labelColor`；按下反馈：TouchDown 时整颗胶囊 `alpha = 0.6`，
  TouchUpInside / TouchUpOutside / TouchCancel 时恢复 1.0。
- 为什么：纯文字蓝色按钮在玻璃卡片里像一处"漏空"，没有按键的实体感；
  玻璃胶囊与底部 footer 的两个玻璃按钮（`startWrap` / `stopWrap`）是同一做法，
  视觉统一，按下变淡给足反馈。

## T5 主界面玻璃对齐原生观感（浅色同样重要）

- 文件：`app/WBGlass.h` / `app/WBGlass.m`（`WBEffect`、`WBGlassView` →
  `WBGlassEffectView`）。`app/WBStatusViewController.m` 本轮无改动。
- 浅色下改了什么：
  - **描边 alpha 0.45 → 0.12**（`separatorColor colorWithAlphaComponent:0.12`）。
    这是浅色不原生的最大原因：0.45 是一道很重的描边，卡片看起来像"描了粗边的大方块"，
    描边喧宾夺主，玻璃本身的模糊和通透被压住；0.12 只留一丝边缘亮线，
    玻璃的模糊和通透才成为主角，观感立刻接近 iOS 26 原生卡片。
    原生 iOS 26 玻璃的特征就是"几乎没有描边、靠模糊和微光表现厚度"，
    0.12 的动态细描边 + 默认 UIGlassEffect + 透明底，正好是原生玻璃的三要素。
  - UIGlassEffect 保持默认 `init`（不调 tint、不调 style）——已经合规，未动。
  - 玻璃上无 `backgroundColor`（cell 的 `backgroundColor` / `contentView.backgroundColor`
    保持 clear，容器 host 保持 clear）——已经合规，未动；
    弹窗的 `self.view.backgroundColor` 从 `systemBackgroundColor` 改为 `clearColor`（见 T1/T6）。
  - 描边改用动态色并跟随 trait（见 T6 的子类），浅色/深色各自解析出合适的颜色。
  - 导航栏 `configureWithDefaultBackground`、表格 `systemGroupedBackgroundColor`、
    分隔线隐藏——已经合规，未动。
- 为什么这样更接近原生：原生玻璃的"玻璃感"来自三样东西——默认效果的模糊、
  透明底（让后面的内容透进来）、几乎看不见的细描边。旧代码三样里只对了一样半：
  默认效果是对的，透明底是对的，但 0.45 的描边把卡片框成了实心盒子。
  把描边降到 0.12 后，卡片边缘只剩一丝高光，模糊和通透重新成为主角，
  浅色下就和系统导航栏、系统 sheet 的玻璃是一个观感了。

## T6 深色模式必须同样有玻璃

- 文件：`app/WBGlass.h` / `app/WBGlass.m`、`app/WBCreditDetail.m`。
- 改动：
  - 新增 `WBGlassEffectView`（`UIVisualEffectView` 子类）：在
    `traitCollectionDidChange:` 和 `didMoveToWindow` 里用当前 trait 重新取描边色；
    `WBGlassView` 改返回该子类。复用的 cell 也不怕深色切换（描边由子类自己更新）。
  - 回退材质：`UIBlurEffectStyleSystemThickMaterial` →
    `UIBlurEffectStyleSystemMaterial`。
  - 弹窗 `self.view.backgroundColor` 改为 `clearColor`（不再盖不透明底色）。
  - 描边 alpha 0.45 → 0.12（同 T5）。
  - `WBApplyGlassContainer` 加一层保护：宿主已有 `WBGlassEffectView` 时不再叠加，
    保证"一个宿主只挂一层玻璃"。
- 深色验收：卡片有可见模糊与边缘高光，不是纯深灰实心块。

## 深色模式根因

根因是三处叠加，都在 `WBGlass.m` / `WBCreditDetail.m`：

1. **描边色冻结（主因）。** `WBGlassView` 原来写
   `layer.borderColor = [UIColor.separatorColor colorWithAlphaComponent:0.45].CGColor`。
   `CGColor` 是赋值那一刻解析出来的静态值——创建时是什么 trait，取到的就是那个 trait 下的颜色，
   之后切深色/浅色它不再跟随。也就是说深色下描边永远是浅色那次解析出的颜色，
   再叠加 0.45 的重 alpha，卡片边缘变成一道颜色不对、又粗又硬的框，
   玻璃的微光被这道框压住，整张卡片读起来就是一块死板深灰。
   修法：新增 `WBGlassEffectView` 子类，在 `traitCollectionDidChange:` 和
   `didMoveToWindow` 里用当前 trait 重新取色赋值，并把 alpha 降到 0.12。
2. **回退材质太黑。** 低版本回退用的是 `UIBlurEffectStyleSystemThickMaterial`，
   在深色下近乎纯黑、不透，卡片直接变成实心黑块。修法：改用
   `UIBlurEffectStyleSystemMaterial`，带模糊与通透，深浅两色都透。
   （注：用户设备是 iOS 26+，走的是 UIGlassEffect 分支，这条只影响低版本设备，
   但同样要修掉，否则低版本深色下必现 solid block。）
3. **弹窗盖了不透明底。** `WBCreditDetail` 的 `viewDidLoad` 原来设
   `self.view.backgroundColor = systemBackgroundColor`，不透明底色盖在玻璃条下面，
   玻璃没东西可透——模糊的对象是一块实色背景，条本身读起来就是实心卡片。
   修法：弹窗底色改为 `clearColor`，玻璃条直接透到遮罩后的主界面，
   模糊才有东西可糊。

三处修完后，深色下卡片的玻璃由默认 UIGlassEffect（或 SystemMaterial 回退）提供模糊，
描边是跟随 trait 的 0.12 细线，底下不再有实色块挡路——和浅色是同一套玻璃，
只是亮度随系统走。

## 第十二轮（v12）：纯原生液态玻璃，不再自绘任何效果

用户验收通过的做法（原文：「就是这样的效果才是纯原生」）。

### 实现（app/WBGlass.m 全量重写）
```objc
UIGlassEffect *e = [UIGlassEffect effectWithStyle:UIGlassEffectStyleRegular];
e.interactive = YES;                                   // 仅按钮
UIVisualEffectView *v = [[UIVisualEffectView alloc] initWithEffect:e];
v.cornerConfiguration = [UICornerConfiguration configurationWithUniformRadius:
                         [UICornerRadius fixedRadius:18]];
```
- 卡片 / 弹窗卡 / 数据条 / 输入条：`Regular`
- 顶栏启停、弹窗关闭 / 取消 / 保存 / 眼睛：`Clear` + `interactive`
- 分区卡用 `configurationWithTopLeftRadius:topRightRadius:bottomLeftRadius:bottomRightRadius:` 拼整卡
- 圆角统一走 `UIView.cornerConfiguration`，不再用 `layer.cornerRadius` + `masksToBounds`

### 删掉的东西（都试过、都导致"没有玻璃效果"或"不是原生"）
渐变白描边、高光覆层、`shadowPath` 投影、顶部彩色渐变背景、0.97 按压缩放、
`ultraThinMaterial` 兜底、`WBHasSystemGlass()` 版本分叉、`WBBackdropView`。

### 构建
`scripts/build_app.sh`：`-target arm64-apple-ios26.0`、`-Wl,-platform_version ios 26.0 26.0`。
不再保留 iOS 15 适配（用户设备 iOS 27.0）。

### 背景
保持原样：深色纯黑、浅色 RGB(232,232,240)。不改背景。
