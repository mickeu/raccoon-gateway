// WBListPopup.m — 通用列表弹窗（帐号池 / 模型）。
//
// 与积分弹窗（WBCreditDetail）同一套外观：屏幕正中、交叉淡入淡出、遮罩变暗、
// 玻璃卡片圆角 28、宽度 = 屏宽 - 48、最高 70% 屏高，玻璃走 WBApplyGlassContainerPopup
// （v9 的弹窗背景：浅色主背景灰 / 深色纯黑，辉光与描边同主界面）。
// 内容两种排布：Rows（左标题 + 右值，模型倍率用）与 Grid（一行三个格子，账号用）。
#import "WBListPopup.h"
#import "WBGlass.h"

@interface WBListPopup () {
    NSMutableArray<NSDictionary *> *_items;
    WBListPopupMode _mode;
    NSString *_pageTitle;
    NSString *_pageCaption;
    NSString *_actionText;
    UIView *_dim;
    UIView *_card;
    UILabel *_titleLabel;
    UILabel *_captionLabel;
    UIScrollView *_scroll;
    UIStackView *_content;
    CGFloat _cardWidth;
}
@property (nonatomic, copy) void (^onItem)(NSInteger index);
@property (nonatomic, copy) void (^onAction)(void);
@end

@implementation WBListPopup

+ (instancetype)popupWithTitle:(NSString *)title
                       caption:(NSString *)caption
                         items:(NSArray<NSDictionary *> *)items
                          mode:(WBListPopupMode)mode
                    actionText:(NSString *)actionText
                        onItem:(void (^)(NSInteger))onItem
                      onAction:(void (^)(void))onAction {
    WBListPopup *c = [[WBListPopup alloc] initWithNibName:nil bundle:nil];
    c->_items = [items mutableCopy] ?: [NSMutableArray array];
    c->_mode = mode;
    c->_pageTitle = [title copy];
    c->_pageCaption = [caption copy];
    c->_actionText = [actionText copy];
    c.onItem = onItem;
    c.onAction = onAction;
    c.modalPresentationStyle = UIModalPresentationOverFullScreen;
    c.modalTransitionStyle = UIModalTransitionStyleCrossDissolve;
    return c;
}

- (void)reloadWithCaption:(NSString *)caption items:(NSArray<NSDictionary *> *)items {
    self->_pageCaption = [caption copy];
    self->_items = [items mutableCopy] ?: [NSMutableArray array];
    if (self.isViewLoaded) [self rebuildContent];
}

- (void)viewDidLoad {
    [super viewDidLoad];
    self.view.backgroundColor = UIColor.clearColor;

    _dim = [[UIView alloc] init];
    _dim.translatesAutoresizingMaskIntoConstraints = NO;
    _dim.backgroundColor = [UIColor colorWithWhite:0 alpha:0.2];
    [_dim addGestureRecognizer:[[UITapGestureRecognizer alloc] initWithTarget:self action:@selector(close:)]];
    [self.view addSubview:_dim];

    _card = [[UIView alloc] init];
    _card.translatesAutoresizingMaskIntoConstraints = NO;
    [self.view addSubview:_card];
    WBApplyGlassContainerPopup(_card, 28, 0);

    _cardWidth = UIScreen.mainScreen.bounds.size.width - 48;
    CGFloat maxH = UIScreen.mainScreen.bounds.size.height * 0.7;

    UIStackView *outer = [[UIStackView alloc] init];
    outer.axis = UILayoutConstraintAxisVertical;
    outer.spacing = 14;
    outer.translatesAutoresizingMaskIntoConstraints = NO;
    [_card addSubview:outer];

    _titleLabel = [[UILabel alloc] init];
    _titleLabel.text = _pageTitle;
    _titleLabel.font = [UIFont systemFontOfSize:17 weight:UIFontWeightSemibold];
    _titleLabel.textColor = [UIColor labelColor];
    _titleLabel.textAlignment = NSTextAlignmentCenter;

    _captionLabel = [[UILabel alloc] init];
    _captionLabel.font = [UIFont systemFontOfSize:13];
    _captionLabel.textColor = [UIColor secondaryLabelColor];
    _captionLabel.textAlignment = NSTextAlignmentCenter;
    _captionLabel.numberOfLines = 0;
    _captionLabel.text = _pageCaption ?: @"";

    _scroll = [[UIScrollView alloc] init];
    _scroll.showsVerticalScrollIndicator = YES;
    _scroll.alwaysBounceVertical = NO;
    _content = [[UIStackView alloc] init];
    _content.axis = UILayoutConstraintAxisVertical;
    _content.spacing = 8;
    _content.translatesAutoresizingMaskIntoConstraints = NO;
    [_scroll addSubview:_content];

    [outer addArrangedSubview:_titleLabel];
    if (_pageCaption.length) [outer addArrangedSubview:_captionLabel];
    [outer addArrangedSubview:_scroll];
    if (_actionText.length) [outer addArrangedSubview:[self capsuleButton:_actionText accent:YES action:@selector(actionTapped:)]];

    UIView *close = [self capsuleButton:@"关闭" accent:NO action:@selector(close:)];
    [outer addArrangedSubview:close];

    [NSLayoutConstraint activateConstraints:@[
        [_dim.leadingAnchor constraintEqualToAnchor:self.view.leadingAnchor],
        [_dim.trailingAnchor constraintEqualToAnchor:self.view.trailingAnchor],
        [_dim.topAnchor constraintEqualToAnchor:self.view.topAnchor],
        [_dim.bottomAnchor constraintEqualToAnchor:self.view.bottomAnchor],

        [_card.centerXAnchor constraintEqualToAnchor:self.view.centerXAnchor],
        [_card.centerYAnchor constraintEqualToAnchor:self.view.centerYAnchor],
        [_card.widthAnchor constraintEqualToConstant:_cardWidth],
        [_card.heightAnchor constraintLessThanOrEqualToConstant:maxH],
        [_card.topAnchor constraintGreaterThanOrEqualToAnchor:self.view.safeAreaLayoutGuide.topAnchor constant:16],

        [outer.leadingAnchor constraintEqualToAnchor:_card.leadingAnchor constant:20],
        [outer.trailingAnchor constraintEqualToAnchor:_card.trailingAnchor constant:-20],
        [outer.topAnchor constraintEqualToAnchor:_card.topAnchor constant:20],
        [outer.bottomAnchor constraintEqualToAnchor:_card.bottomAnchor constant:-20],

        [_content.leadingAnchor constraintEqualToAnchor:_scroll.contentLayoutGuide.leadingAnchor],
        [_content.trailingAnchor constraintEqualToAnchor:_scroll.contentLayoutGuide.trailingAnchor],
        [_content.topAnchor constraintEqualToAnchor:_scroll.contentLayoutGuide.topAnchor],
        [_content.bottomAnchor constraintEqualToAnchor:_scroll.contentLayoutGuide.bottomAnchor],
        [_content.widthAnchor constraintEqualToAnchor:_scroll.frameLayoutGuide.widthAnchor],
    ]];

    // 高度跟内容走（低优先级，内容少时卡片自动缩），超过上限就在弹窗内滚动。
    NSLayoutConstraint *fit = [_scroll.heightAnchor constraintEqualToAnchor:_content.heightAnchor];
    fit.priority = UILayoutPriorityDefaultHigh - 10;
    fit.active = YES;
    [_scroll.heightAnchor constraintLessThanOrEqualToConstant:maxH - 190].active = YES;

    [self rebuildContent];
}

// 内容重建：先清空再按 mode 铺格子或列表行（数据和数量都可能变）。
- (void)rebuildContent {
    for (UIView *v in [_content.arrangedSubviews copy]) {
        [_content removeArrangedSubview:v];
        [v removeFromSuperview];
    }
    _captionLabel.text = _pageCaption ?: @"";
    if (_mode == WBListPopupModeGrid) {
        NSInteger perRow = 2;
        for (NSInteger i = 0; i < (NSInteger)_items.count; i += perRow) {
            NSMutableArray<UIView *> *chips = [NSMutableArray array];
            for (NSInteger j = i; j < MIN((NSInteger)_items.count, i + perRow); j++) {
                [chips addObject:[self gridChip:_items[j] index:j]];
            }
            // 不足三个时补空视图，保持列宽一致（用户要求均匀分布）。
            while (chips.count < perRow) {
                UIView *pad = [[UIView alloc] init];
                [chips addObject:pad];
            }
            UIStackView *row = [[UIStackView alloc] initWithArrangedSubviews:chips];
            row.axis = UILayoutConstraintAxisHorizontal;
            row.distribution = UIStackViewDistributionFillEqually;
            row.alignment = UIStackViewAlignmentFill;
            row.spacing = 8;
            [_content addArrangedSubview:row];
        }
    } else if (_mode == WBListPopupModeLogs) {
        for (NSInteger i = 0; i < (NSInteger)_items.count; i++) {
            [_content addArrangedSubview:[self logRow:_items[i] index:i]];
        }
    } else {
        for (NSInteger i = 0; i < (NSInteger)_items.count; i++) {
            [_content addArrangedSubview:[self listRow:_items[i] index:i]];
        }
    }
    if (_items.count == 0) {
        UILabel *empty = [[UILabel alloc] init];
        empty.text = @"（暂无数据）";
        empty.font = [UIFont systemFontOfSize:14];
        empty.textColor = [UIColor secondaryLabelColor];
        empty.textAlignment = NSTextAlignmentCenter;
        [_content addArrangedSubview:empty];
    }
}

// Rows 模式的一行：左标题、右值（倍率这类短值），整行可点。
- (UIView *)listRow:(NSDictionary *)item index:(NSInteger)index {
    UILabel *left = [[UILabel alloc] init];
    left.text = item[@"text"] ?: @"";
    left.font = [UIFont systemFontOfSize:14];
    left.textColor = [UIColor labelColor];
    left.adjustsFontSizeToFitWidth = YES;
    left.minimumScaleFactor = 0.6;   // 模型名要完整显示，不留省略号

    UILabel *right = [[UILabel alloc] init];
    right.text = item[@"detail"] ?: @"—";
    right.font = [UIFont monospacedDigitSystemFontOfSize:15 weight:UIFontWeightMedium];
    right.textColor = item[@"tint"] ?: [UIColor secondaryLabelColor];
    right.textAlignment = NSTextAlignmentRight;
    [right setContentHuggingPriority:UILayoutPriorityRequired forAxis:UILayoutConstraintAxisHorizontal];

    UIStackView *row = [[UIStackView alloc] initWithArrangedSubviews:@[left, right]];
    row.axis = UILayoutConstraintAxisHorizontal;
    row.alignment = UIStackViewAlignmentCenter;
    row.spacing = 12;
    row.layoutMargins = UIEdgeInsetsMake(0, 4, 0, 4);
    row.layoutMarginsRelativeArrangement = YES;
    [row.heightAnchor constraintGreaterThanOrEqualToConstant:34].active = YES;

    UITapGestureRecognizer *tap = [[UITapGestureRecognizer alloc] initWithTarget:self action:@selector(rowTapped:)];
    row.tag = index;
    row.userInteractionEnabled = YES;
    [row addGestureRecognizer:tap];
    return row;
}

// Logs 模式的一行：整条日志按卡片宽度自动折成多行，字号固定不缩、不截断。
- (UIView *)logRow:(NSDictionary *)item index:(NSInteger)index {
    NSMutableParagraphStyle *ps = [[NSMutableParagraphStyle alloc] init];
    ps.lineSpacing = 2;                                    // 折行后两行不糊在一起
    ps.lineBreakMode = NSLineBreakByCharWrapping;           // 日志里全是路径/JSON，没有空格可断，按字符折

    UILabel *line = [[UILabel alloc] init];
    line.translatesAutoresizingMaskIntoConstraints = NO;
    line.attributedText = [[NSAttributedString alloc] initWithString:(item[@"text"] ?: @"")
                                                          attributes:@{NSFontAttributeName: [UIFont monospacedSystemFontOfSize:15 weight:UIFontWeightRegular],
                                                                       NSForegroundColorAttributeName: [UIColor labelColor],
                                                                       NSParagraphStyleAttributeName: ps}];
    line.numberOfLines = 0;                                 // 关键：多行，不再 adjustsFontSizeToFitWidth 缩小
    line.textAlignment = NSTextAlignmentLeft;

    UIView *row = [[UIView alloc] init];
    row.translatesAutoresizingMaskIntoConstraints = NO;
    [row addSubview:line];
    [NSLayoutConstraint activateConstraints:@[
        [line.leadingAnchor constraintEqualToAnchor:row.leadingAnchor constant:4],
        [line.trailingAnchor constraintEqualToAnchor:row.trailingAnchor constant:-4],
        [line.topAnchor constraintEqualToAnchor:row.topAnchor constant:3],
        [line.bottomAnchor constraintEqualToAnchor:row.bottomAnchor constant:-3],
    ]];
    row.tag = index;
    return row;
}

// Grid 模式的一个格子：号码在上、状态在下，点格子回传序号。
- (UIView *)gridChip:(NSDictionary *)item index:(NSInteger)index {
    UIView *chip = [[UIView alloc] init];
    chip.layer.cornerRadius = 10;
    chip.layer.cornerCurve = (CALayerCornerCurve)@"continuous";
    chip.backgroundColor = [UIColor tertiarySystemFillColor];

    UILabel *num = [[UILabel alloc] init];
    num.translatesAutoresizingMaskIntoConstraints = NO;
    num.text = item[@"text"] ?: @"";
    num.font = [UIFont monospacedDigitSystemFontOfSize:13 weight:UIFontWeightSemibold];
    num.textColor = [UIColor labelColor];
    num.textAlignment = NSTextAlignmentCenter;
    num.adjustsFontSizeToFitWidth = YES;
    num.minimumScaleFactor = 0.7;
    [chip addSubview:num];

    UILabel *st = [[UILabel alloc] init];
    st.translatesAutoresizingMaskIntoConstraints = NO;
    st.text = item[@"detail"] ?: @"";
    st.font = [UIFont systemFontOfSize:10.5];
    st.textColor = item[@"tint"] ?: [UIColor secondaryLabelColor];
    st.textAlignment = NSTextAlignmentCenter;
    st.adjustsFontSizeToFitWidth = YES;
    st.minimumScaleFactor = 0.7;
    [chip addSubview:st];

    [NSLayoutConstraint activateConstraints:@[
        [num.leadingAnchor constraintEqualToAnchor:chip.leadingAnchor constant:4],
        [num.trailingAnchor constraintEqualToAnchor:chip.trailingAnchor constant:-4],
        [num.topAnchor constraintEqualToAnchor:chip.topAnchor constant:7],
        [st.leadingAnchor constraintEqualToAnchor:chip.leadingAnchor constant:4],
        [st.trailingAnchor constraintEqualToAnchor:chip.trailingAnchor constant:-4],
        [st.topAnchor constraintEqualToAnchor:num.bottomAnchor constant:1],
        [st.bottomAnchor constraintLessThanOrEqualToAnchor:chip.bottomAnchor constant:-7],
        [chip.heightAnchor constraintEqualToConstant:50],
    ]];

    chip.tag = index;
    chip.userInteractionEnabled = YES;
    [chip addGestureRecognizer:[[UITapGestureRecognizer alloc] initWithTarget:self action:@selector(rowTapped:)]];
    return chip;
}

// 玻璃胶囊按钮：与积分弹窗的关闭按钮同款（高 44、圆角 23）。
- (UIView *)capsuleButton:(NSString *)title accent:(BOOL)accent action:(SEL)action {
    UIButton *b = [UIButton buttonWithType:UIButtonTypeSystem];
    [b setTitle:title forState:UIControlStateNormal];
    b.titleLabel.font = [UIFont systemFontOfSize:17 weight:UIFontWeightSemibold];
    [b setTitleColor:(accent ? [UIColor systemBlueColor] : [UIColor labelColor]) forState:UIControlStateNormal];
    b.backgroundColor = UIColor.clearColor;
    [b addTarget:self action:action forControlEvents:UIControlEventTouchUpInside];

    UIView *wrap = [[UIView alloc] init];
    wrap.translatesAutoresizingMaskIntoConstraints = NO;
    b.translatesAutoresizingMaskIntoConstraints = NO;
    [wrap addSubview:b];
    [NSLayoutConstraint activateConstraints:@[
        [b.leadingAnchor constraintEqualToAnchor:wrap.leadingAnchor],
        [b.trailingAnchor constraintEqualToAnchor:wrap.trailingAnchor],
        [b.topAnchor constraintEqualToAnchor:wrap.topAnchor],
        [b.bottomAnchor constraintEqualToAnchor:wrap.bottomAnchor],
        [wrap.heightAnchor constraintEqualToConstant:44],
    ]];
    WBApplyGlassContainerPopup(wrap, 23, 0);
    return wrap;
}

- (void)rowTapped:(UITapGestureRecognizer *)g {
    if (self.onItem) self.onItem(g.view.tag);
}

- (void)actionTapped:(id)sender {
    if (!self.onAction) return;
    void (^act)(void) = self.onAction;
    [self dismissViewControllerAnimated:YES completion:^{ act(); }];
}

- (void)close:(id)sender {
    [self dismissViewControllerAnimated:YES completion:nil];
}

@end
