// WBInputPopup.m — 玻璃输入弹窗（添加账号）与玻璃确认弹窗（账号操作确认）。
//
// 外壳沿用 WBListPopup：OverFullScreen + CrossDissolve、居中玻璃卡（圆角 28、
// 宽 = 屏宽 - 48、高 ≤ 70% 屏高）、遮罩 black 0.12、点遮罩关闭。
// 输入条与按钮全部是原生系统玻璃（Regular / Clear + interactive），
// 不用 UIAlertController，不用 sheet。
#import "WBInputPopup.h"
#import "WBGlass.h"

typedef NS_ENUM(NSInteger, WBInputPopupMode) {
    WBInputPopupModeInput,    // 添加账号：两条输入 + 取消/添加
    WBInputPopupModeConfirm,  // 确认操作：纯按钮，无输入框
    WBInputPopupModeSingle,   // 单行输入：一条输入条 + 取消/保存
};

@interface WBInputPopup () <UITextFieldDelegate> {
    WBInputPopupMode _mode;
    NSString *_pageTitle;
    NSString *_pageMessage;
    NSString *_confirmTitle;
    UIView *_dim;
    UIView *_card;
    NSLayoutConstraint *_cardCenterY;
    CGFloat _cardWidth;
    UITextField *_phoneField;
    UITextField *_passwordField;
    UIButton *_eyeButton;
}
@property (nonatomic, copy) void (^onAdd)(NSString *phoneText, NSString *passwordText);
@property (nonatomic, copy) void (^onSubmit)(NSString *text);
@property (nonatomic, copy) NSString *singlePlaceholder;
@property (nonatomic, copy) NSString *singleInitial;
@property (nonatomic) BOOL singleSecure;
@property (nonatomic, copy) void (^onConfirm)(void);
@end

@implementation WBInputPopup

+ (instancetype)addAccountPopupWithOnAdd:(void (^)(NSString *, NSString *))onAdd {
    WBInputPopup *c = [[WBInputPopup alloc] initWithNibName:nil bundle:nil];
    c->_mode = WBInputPopupModeInput;
    c->_pageTitle = @"添加账号";
    c->_pageMessage = @"手机号可一次填多个，用逗号或换行分隔。密码留空则沿用已有密码。";
    c.onAdd = onAdd;
    c.modalPresentationStyle = UIModalPresentationOverFullScreen;
    c.modalTransitionStyle = UIModalTransitionStyleCrossDissolve;
    return c;
}

+ (instancetype)inputPopupWithTitle:(NSString *)title
                            message:(NSString *)message
                        placeholder:(NSString *)placeholder
                            initial:(NSString *)initial
                             secure:(BOOL)secure
                           onSubmit:(void (^)(NSString *))onSubmit {
    WBInputPopup *c = [[WBInputPopup alloc] initWithNibName:nil bundle:nil];
    c->_mode = WBInputPopupModeSingle;
    c->_pageTitle = [title copy];
    c->_pageMessage = [message copy];
    c.singlePlaceholder = placeholder;
    c.singleInitial = initial;
    c.singleSecure = secure;
    c.onSubmit = onSubmit;
    c.modalPresentationStyle = UIModalPresentationOverFullScreen;
    c.modalTransitionStyle = UIModalTransitionStyleCrossDissolve;
    return c;
}

+ (instancetype)confirmPopupWithTitle:(NSString *)title
                              message:(NSString *)message
                         confirmTitle:(NSString *)confirmTitle
                            onConfirm:(void (^)(void))onConfirm {
    WBInputPopup *c = [[WBInputPopup alloc] initWithNibName:nil bundle:nil];
    c->_mode = WBInputPopupModeConfirm;
    c->_pageTitle = [title copy];
    c->_pageMessage = [message copy];
    c->_confirmTitle = [confirmTitle copy];
    c.onConfirm = onConfirm;
    c.modalPresentationStyle = UIModalPresentationOverFullScreen;
    c.modalTransitionStyle = UIModalTransitionStyleCrossDissolve;
    return c;
}

- (void)viewDidLoad {
    [super viewDidLoad];
    self.view.backgroundColor = UIColor.clearColor;

    _dim = [[UIView alloc] init];
    _dim.translatesAutoresizingMaskIntoConstraints = NO;
    _dim.backgroundColor = [UIColor colorWithWhite:0 alpha:0.12];
    [_dim addGestureRecognizer:[[UITapGestureRecognizer alloc] initWithTarget:self action:@selector(close:)]];
    [self.view addSubview:_dim];

    _card = [[UIView alloc] init];
    _card.translatesAutoresizingMaskIntoConstraints = NO;
    [self.view addSubview:_card];
    WBApplyGlassContainerPopup(_card, 28, 0);
    WBApplyPopupCardShadow(_card);

    _cardWidth = UIScreen.mainScreen.bounds.size.width - 48;
    CGFloat maxH = UIScreen.mainScreen.bounds.size.height * 0.7;

    UIStackView *outer = [[UIStackView alloc] init];
    outer.axis = UILayoutConstraintAxisVertical;
    outer.spacing = 14;
    outer.translatesAutoresizingMaskIntoConstraints = NO;
    [_card addSubview:outer];

    UILabel *titleLabel = [[UILabel alloc] init];
    titleLabel.text = _pageTitle;
    titleLabel.font = [UIFont systemFontOfSize:17 weight:UIFontWeightSemibold];
    titleLabel.textColor = [UIColor labelColor];
    titleLabel.textAlignment = NSTextAlignmentCenter;
    [outer addArrangedSubview:titleLabel];

    if (_pageMessage.length) {
        UILabel *msgLabel = [[UILabel alloc] init];
        msgLabel.text = _pageMessage;
        msgLabel.font = [UIFont systemFontOfSize:13];
        msgLabel.textColor = [UIColor secondaryLabelColor];
        msgLabel.textAlignment = NSTextAlignmentCenter;
        msgLabel.numberOfLines = 0;
        [outer addArrangedSubview:msgLabel];
    }

    if (_mode == WBInputPopupModeSingle) {
        UITextField * __autoreleasing tf = nil;
        UIView *bar = [self inputBarWithPlaceholder:(self.singlePlaceholder ?: @"")
                                       keyboardType:UIKeyboardTypeDefault
                                             secure:self.singleSecure
                                          textField:&tf];
        tf.text = self.singleInitial ?: @"";
        tf.autocapitalizationType = UITextAutocapitalizationTypeNone;
        tf.autocorrectionType = UITextAutocorrectionTypeNo;
        _phoneField = tf;   // 单行模式复用 _phoneField 取文本
        [outer addArrangedSubview:bar];
        [outer addArrangedSubview:[self buttonRowWithLeftTitle:@"取消"
                                                   leftColor:[UIColor secondaryLabelColor]
                                                  rightTitle:@"保存"
                                                  rightColor:[UIColor labelColor]
                                                  rightAction:@selector(submitTapped:)]];
    } else if (_mode == WBInputPopupModeInput) {
        UIView *phone = [self phoneBar];
        [outer addArrangedSubview:phone];
        [outer addArrangedSubview:[self passwordBar]];
        [outer setCustomSpacing:10 afterView:phone];  // 两条输入条之间 10pt
        [outer addArrangedSubview:[self buttonRowWithLeftTitle:@"取消"
                                                   leftColor:[UIColor secondaryLabelColor]
                                                  rightTitle:@"添加"
                                                  rightColor:[UIColor labelColor]
                                                  rightAction:@selector(addTapped:)]];
    } else {
        [outer addArrangedSubview:[self buttonRowWithLeftTitle:@"取消"
                                                   leftColor:[UIColor secondaryLabelColor]
                                                  rightTitle:_confirmTitle ?: @"确认"
                                                  rightColor:[UIColor systemRedColor]
                                                  rightAction:@selector(confirmTapped:)]];
    }

    _cardCenterY = [_card.centerYAnchor constraintEqualToAnchor:self.view.centerYAnchor];
    [NSLayoutConstraint activateConstraints:@[
        [_dim.leadingAnchor constraintEqualToAnchor:self.view.leadingAnchor],
        [_dim.trailingAnchor constraintEqualToAnchor:self.view.trailingAnchor],
        [_dim.topAnchor constraintEqualToAnchor:self.view.topAnchor],
        [_dim.bottomAnchor constraintEqualToAnchor:self.view.bottomAnchor],

        [_card.centerXAnchor constraintEqualToAnchor:self.view.centerXAnchor],
        _cardCenterY,
        [_card.widthAnchor constraintEqualToConstant:_cardWidth],
        [_card.heightAnchor constraintLessThanOrEqualToConstant:maxH],
        [_card.topAnchor constraintGreaterThanOrEqualToAnchor:self.view.safeAreaLayoutGuide.topAnchor constant:16],

        [outer.leadingAnchor constraintEqualToAnchor:_card.leadingAnchor constant:20],
        [outer.trailingAnchor constraintEqualToAnchor:_card.trailingAnchor constant:-20],
        [outer.topAnchor constraintEqualToAnchor:_card.topAnchor constant:20],
        [outer.bottomAnchor constraintEqualToAnchor:_card.bottomAnchor constant:-20],
    ]];
}

- (void)viewWillAppear:(BOOL)animated {
    [super viewWillAppear:animated];
    if (_mode != WBInputPopupModeConfirm) {
        [[NSNotificationCenter defaultCenter] addObserver:self
                                                 selector:@selector(keyboardWillChangeFrame:)
                                                     name:UIKeyboardWillChangeFrameNotification
                                                   object:nil];
    }
}

- (void)viewWillDisappear:(BOOL)animated {
    [super viewWillDisappear:animated];
    [[NSNotificationCenter defaultCenter] removeObserver:self
                                                    name:UIKeyboardWillChangeFrameNotification
                                                  object:nil];
}

// 一条玻璃输入条：玻璃胶囊（圆角 16，高 44），内部 UITextField 左缩进 14、
// 字号 15、clearButtonMode = WhileEditing，tintColor 系统默认。
- (UIView *)inputBarWithPlaceholder:(NSString *)placeholder
                       keyboardType:(UIKeyboardType)keyboardType
                             secure:(BOOL)secure
                          textField:(UITextField **)outField {
    UIView *bar = [[UIView alloc] init];
    bar.translatesAutoresizingMaskIntoConstraints = NO;

    UITextField *tf = [[UITextField alloc] init];
    tf.translatesAutoresizingMaskIntoConstraints = NO;
    tf.placeholder = placeholder;
    tf.font = [UIFont systemFontOfSize:15];
    tf.keyboardType = keyboardType;
    tf.clearButtonMode = UITextFieldViewModeWhileEditing;
    tf.secureTextEntry = secure;
    tf.delegate = self;
    tf.returnKeyType = secure ? UIReturnKeyDone : UIReturnKeyNext;
    [bar addSubview:tf];
    if (outField) *outField = tf;

    [bar.heightAnchor constraintEqualToConstant:44].active = YES;
    if (secure) {
        // 密码条右侧"眼睛"按钮：玻璃小圆 28 / 圆角 14，点一下切换明文/密文。
        UIButton *eye = [UIButton buttonWithType:UIButtonTypeSystem];
        [eye setImage:[UIImage systemImageNamed:@"eye"] forState:UIControlStateNormal];
        eye.tintColor = [UIColor secondaryLabelColor];
        [eye addTarget:self action:@selector(togglePasswordVisibility:) forControlEvents:UIControlEventTouchUpInside];
        _eyeButton = eye;

        UIView *eyeWrap = [[UIView alloc] init];
        eyeWrap.translatesAutoresizingMaskIntoConstraints = NO;
        eye.translatesAutoresizingMaskIntoConstraints = NO;
        [eyeWrap addSubview:eye];
        [NSLayoutConstraint activateConstraints:@[
            [eye.leadingAnchor constraintEqualToAnchor:eyeWrap.leadingAnchor],
            [eye.trailingAnchor constraintEqualToAnchor:eyeWrap.trailingAnchor],
            [eye.topAnchor constraintEqualToAnchor:eyeWrap.topAnchor],
            [eye.bottomAnchor constraintEqualToAnchor:eyeWrap.bottomAnchor],
        ]];
        [bar addSubview:eyeWrap];
        WBApplyGlassContainerClear(eyeWrap, 14, 0, nil);
        [NSLayoutConstraint activateConstraints:@[
            [tf.leadingAnchor constraintEqualToAnchor:bar.leadingAnchor constant:14],
            [tf.trailingAnchor constraintEqualToAnchor:eyeWrap.leadingAnchor constant:-8],
            [tf.centerYAnchor constraintEqualToAnchor:bar.centerYAnchor],
            [eyeWrap.trailingAnchor constraintEqualToAnchor:bar.trailingAnchor constant:-8],
            [eyeWrap.centerYAnchor constraintEqualToAnchor:bar.centerYAnchor],
            [eyeWrap.widthAnchor constraintEqualToConstant:28],
            [eyeWrap.heightAnchor constraintEqualToConstant:28],
        ]];
    } else {
        [NSLayoutConstraint activateConstraints:@[
            [tf.leadingAnchor constraintEqualToAnchor:bar.leadingAnchor constant:14],
            [tf.trailingAnchor constraintEqualToAnchor:bar.trailingAnchor constant:-14],
            [tf.centerYAnchor constraintEqualToAnchor:bar.centerYAnchor],
        ]];
    }
    WBApplyGlassContainer(bar, 16, 0);
    return bar;
}

- (UIView *)phoneBar {
    UITextField * __autoreleasing tf = nil;
    UIView *bar = [self inputBarWithPlaceholder:@"手机号，如 13800138000"
                                   keyboardType:UIKeyboardTypeNumbersAndPunctuation
                                         secure:NO
                                      textField:&tf];
    _phoneField = tf;
    return bar;
}

- (UIView *)passwordBar {
    UITextField * __autoreleasing tf = nil;
    UIView *bar = [self inputBarWithPlaceholder:@"密码（可留空）"
                                   keyboardType:UIKeyboardTypeDefault
                                         secure:YES
                                      textField:&tf];
    _passwordField = tf;
    return bar;
}

// 底部按钮行：两个玻璃胶囊并排（左取消、右确认/添加），高 40、圆角 20。
// 按下靠 isInteractive 系统反馈，不自己做缩放。
- (UIView *)buttonRowWithLeftTitle:(NSString *)leftTitle
                         leftColor:(UIColor *)leftColor
                        rightTitle:(NSString *)rightTitle
                        rightColor:(UIColor *)rightColor
                       rightAction:(SEL)rightAction {
    UIView *left = [self glassButtonWithTitle:leftTitle textColor:leftColor action:@selector(close:)];
    UIView *right = [self glassButtonWithTitle:rightTitle textColor:rightColor action:rightAction];

    UIStackView *row = [[UIStackView alloc] initWithArrangedSubviews:@[left, right]];
    row.axis = UILayoutConstraintAxisHorizontal;
    row.distribution = UIStackViewDistributionFillEqually;
    row.spacing = 10;
    row.translatesAutoresizingMaskIntoConstraints = NO;
    [row.heightAnchor constraintEqualToConstant:40].active = YES;
    return row;
}

- (UIView *)glassButtonWithTitle:(NSString *)title textColor:(UIColor *)color action:(SEL)action {
    UIButton *b = [UIButton buttonWithType:UIButtonTypeSystem];
    [b setTitle:title forState:UIControlStateNormal];
    b.titleLabel.font = [UIFont systemFontOfSize:17 weight:UIFontWeightSemibold];
    [b setTitleColor:color forState:UIControlStateNormal];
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
    ]];
    WBApplyGlassContainerClear(wrap, 20, 0, nil);
    return wrap;
}

// 密码明文/密文切换。切换 secureTextEntry 时 iOS 可能清掉正在编辑的文本，
// 先存后恢复；正在编辑就保持第一响应者，键盘不闪。
- (void)togglePasswordVisibility:(UIButton *)sender {
    NSString *text = _passwordField.text ?: @"";
    BOOL wasFirstResponder = [_passwordField isFirstResponder];
    _passwordField.secureTextEntry = !_passwordField.secureTextEntry;
    _passwordField.text = text;
    [sender setImage:[UIImage systemImageNamed:(_passwordField.secureTextEntry ? @"eye" : @"eye.slash")]
            forState:UIControlStateNormal];
    if (wasFirstResponder) [_passwordField becomeFirstResponder];
}

// 键盘弹出时整张卡上移，键盘收起回位。动画跟随系统曲线（duration + curve
// 都从通知里取），卡片底边与键盘顶保持 16pt 间距。
- (void)keyboardWillChangeFrame:(NSNotification *)note {
    NSDictionary *info = note.userInfo;
    if (!info) return;
    CGRect endFrame = [info[UIKeyboardFrameEndUserInfoKey] CGRectValue];
    NSTimeInterval duration = [info[UIKeyboardAnimationDurationUserInfoKey] doubleValue];
    UIViewAnimationCurve curve = (UIViewAnimationCurve)[info[UIKeyboardAnimationCurveUserInfoKey] integerValue];
    CGRect kbInView = [self.view convertRect:endFrame fromView:nil];
    CGFloat overlap = CGRectGetMaxY(_card.frame) - kbInView.origin.y + 16;
    _cardCenterY.constant = -MAX(0, overlap);
    [UIView animateWithDuration:duration
                          delay:0
                        options:(curve << 16) | UIViewAnimationOptionBeginFromCurrentState
                     animations:^{
                         [self.view layoutIfNeeded];
                     }
                     completion:nil];
}

- (BOOL)textFieldShouldReturn:(UITextField *)textField {
    if (textField == _phoneField) {
        [_passwordField becomeFirstResponder];
    } else {
        [textField resignFirstResponder];
    }
    return YES;
}

- (void)close:(id)sender {
    [self.view endEditing:YES];
    [self dismissViewControllerAnimated:YES completion:nil];
}

// 点"添加"：先关弹窗，再把手机号/密码原样回传给调用方（解析与写回由调用方做，
// 和原来 UIAlertController 的行为一致：alert 也是点按钮即关，toast 在之后出）。
- (void)addTapped:(id)sender {
    NSString *phone = _phoneField.text ?: @"";
    NSString *pwd = _passwordField.text ?: @"";
    void (^add)(NSString *, NSString *) = self.onAdd;
    [self.view endEditing:YES];
    [self dismissViewControllerAnimated:YES completion:^{
        if (add) add(phone, pwd);
    }];
}

// 单行输入保存
- (void)submitTapped:(id)sender {
    NSString *text = _phoneField.text ?: @"";
    void (^submit)(NSString *) = self.onSubmit;
    [self.view endEditing:YES];
    [self dismissViewControllerAnimated:YES completion:^{
        if (submit) submit(text);
    }];
}

// 点确认：先关弹窗，再回调（和原来 UIAlertAction 的行为一致）。
- (void)confirmTapped:(id)sender {
    void (^confirm)(void) = self.onConfirm;
    [self dismissViewControllerAnimated:YES completion:^{
        if (confirm) confirm();
    }];
}

@end
