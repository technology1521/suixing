package com.codex666ai.suixing;

import android.content.ClipData;
import android.content.ClipboardManager;
import android.graphics.Typeface;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.view.inputmethod.EditorInfo;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.TextView;

import java.util.regex.Matcher;
import java.util.regex.Pattern;

/** Pairing inputs live only on the form. A confirmation replaces the form. */
final class UiPairing {
    private static final int MAX_ADDRESS = 2048;
    private static final Pattern CONFIRM = Pattern.compile("(?<![0-9])[0-9]{6}(?![0-9])");
    private final MainActivity a;
    private final Ui ui;
    private EditText address, digits;
    private TextView submit, paste, error, scan;
    private boolean included;

    UiPairing(MainActivity activity) {
        a = activity;
        ui = activity.ui;
    }

    void open(Runnable previous) { open(previous, null); }

    void open(Runnable previous, String prefill) {
        a.startPage(previous);
        ui.add(a.page, ui.heading("连接电脑", a::onBackPressed));
        LinearLayout body = a.body();
        scan = ui.add(body, ui.button("扫一扫连接电脑", ui.tint, ui.green, false,
                () -> a.scan(value -> {
                    if (value == null) return;
                    address.setText(value);
                    address.setSelection(0);
                    address.clearFocus();
                    a.closeKeyboard();
                })));
        ui.gap(body, 10);
        LinearLayout label = ui.add(body, ui.row());
        ui.grow(label, ui.text("连接串或服务地址", 15, ui.ink, true));
        paste = ui.add(label, ui.link("粘贴连接串", ui.green, this::paste));
        address = ui.add(body, ui.field("https://", InputType.TYPE_CLASS_TEXT
                | InputType.TYPE_TEXT_VARIATION_URI | InputType.TYPE_TEXT_FLAG_NO_SUGGESTIONS, MAX_ADDRESS));
        address.setContentDescription("连接串或服务地址");
        address.setTextDirection(View.TEXT_DIRECTION_LTR);
        address.setSelectAllOnFocus(true);
        address.setImeOptions(EditorInfo.IME_ACTION_NEXT | EditorInfo.IME_FLAG_NO_EXTRACT_UI
                | EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING);
        ui.gap(body, 10);
        String help = "打开电脑上的随行连接器，扫描二维码或粘贴完整连接串。";
        TextView target = ui.add(body, ui.small(help));
        target.setTextDirection(View.TEXT_DIRECTION_LTR);
        ui.gap(body, 20);
        ui.add(body, ui.text("配对码", 15, ui.ink, true));
        ui.gap(body, 8);
        digits = ui.add(body, ui.field("12 位配对码", InputType.TYPE_CLASS_NUMBER, 24));
        digits.setGravity(Gravity.CENTER);
        digits.setLetterSpacing(.08f);
        digits.setTextSize(18);
        ui.gap(body, 16);
        error = ui.add(body, ui.notice("", ui.warn, ui.red));
        error.setVisibility(View.GONE);
        ui.gap(body, 8);
        submit = ui.add(body, ui.primary("配对电脑", this::submit));
        ui.gap(body, 12);
        ui.add(body, ui.centered(ui.small("下一步，在电脑上输入手机显示的 6 位核对码。")));
        ui.add(body, ui.link("如何连接多台电脑？", ui.green, this::help));
        ui.watch(address, value -> {
            included = value.contains("#code=") || value.contains("&code=");
            if (digits.length() != 0) digits.setText("");
            try {
                WireHttp.Address parsed = WireHttp.parse(value);
                target.setText("请核对电脑地址 " + parsed.origin +
                        (parsed.pin == null ? "\n中继连接 · 手机和电脑可使用不同网络" :
                                "\n局域网直连 · 手机需能访问电脑内网地址\n证书指纹 " +
                                parsed.pin.substring(0, 8) + "…" + parsed.pin.substring(56)));
            } catch (MobileClient.Notice ignored) {
                target.setText(help);
            }
            digits.setHint(included ? "连接串已包含配对码" : "12 位配对码");
            ui.enable(digits, !included);
            error.setVisibility(View.GONE);
        });
        ui.watch(digits, value -> error.setVisibility(View.GONE));
        address.setText(prefill == null ? a.client.site() : prefill);
        address.setSelection(0);
        address.setOnEditorActionListener((v, action, event) -> {
            if (digits.isEnabled()) digits.requestFocus();
            else submit();
            return true;
        });
        digits.setOnEditorActionListener((v, action, event) -> {
            submit();
            return true;
        });
    }

    private void paste() {
        if (a.locked()) return;
        try {
            ClipboardManager clipboard = a.getSystemService(ClipboardManager.class);
            ClipData clip = clipboard == null ? null : clipboard.getPrimaryClip();
            CharSequence value = clip == null || clip.getItemCount() == 0 ? null : clip.getItemAt(0).getText();
            if (value != null && value.length() <= MAX_ADDRESS) {
                String text = value.toString().trim();
                String decoded = PairLink.decode(text);
                if (decoded != null) text = decoded;
                if (text.regionMatches(true, 0, "https://", 0, 8)) {
                    address.setText(text);
                    address.setSelection(0);
                    a.closeKeyboard();
                    return;
                }
            }
            problem("请复制电脑显示的连接串或随行配对链接。");
        } catch (SecurityException denied) {
            problem("无法读取剪贴板，请长按地址栏粘贴。");
        }
    }

    private void problem(String message) {
        a.lockActions(false);
        address.setEnabled(true);
        ui.enable(digits, !included);
        ui.enable(submit, true);
        ui.enable(paste, true);
        ui.enable(scan, true);
        error.setText(message);
        error.setVisibility(View.VISIBLE);
    }

    private void submit() {
        if (a.locked()) return;
        a.closeKeyboard();
        String typed = address.getText().toString().trim();
        String linked = PairLink.decode(typed);
        if (linked != null) {
            address.setText(linked);
            address.setSelection(0);
            return;
        }
        String input = typed;
        String manual = digits.getText().toString();
        a.lockActions(true);
        address.setEnabled(false);
        digits.setEnabled(false);
        ui.enable(submit, false);
        ui.enable(paste, false);
        ui.enable(scan, false);
        a.run(() -> {
            String site = MobileClient.parseSite(input);
            String embedded = MobileClient.parseCode(input);
            String code = embedded.isEmpty() ? manual : embedded;
            if (!code.matches("[0-9]{12}")) {
                throw new IllegalArgumentException("请输入电脑显示的 12 位配对码，或粘贴完整连接串。");
            }
            return new String[]{site, code};
        }, values -> {
            address.setText("");
            digits.setText("");
            confirm(values[0], values[1]);
        }, this::problem);
    }

    private void confirm(String site, String code) {
        a.startPage(a::home);
        a.lockActions(true);
        int screen = a.generation();
        ui.add(a.page, ui.brand());
        LinearLayout body = a.body();
        body.setGravity(Gravity.CENTER);
        ui.add(body, ui.centered(ui.text("在电脑上确认", 26, ui.ink, true)));
        ui.gap(body, 12);
        ui.add(body, ui.centered(ui.small(MainActivity.origin(site))));
        ui.gap(body, 22);
        LinearLayout card = ui.add(body, ui.pad(ui.col(), 15, 20));
        card.setBackground(ui.shape(ui.tint, 20, false));
        ui.add(card, ui.centered(ui.small("6 位核对码")));
        ui.gap(card, 10);
        TextView number = ui.add(card, ui.centered(ui.text("······", 36, ui.green, true)));
        number.setSaveEnabled(false);
        number.setTypeface(Typeface.MONOSPACE, Typeface.BOLD);
        number.setLetterSpacing(.12f);
        number.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        ui.gap(body, 18);
        TextView status = ui.add(body, ui.centered(ui.small("正在连接电脑…")));
        ui.gap(body, 14);
        TextView leave = ui.add(body, ui.link("稍后查看", ui.green, () -> {
            a.lockActions(false);
            a.home();
        }));
        leave.setVisibility(View.GONE);
        a.connect(site, code, message -> a.main.post(() -> {
            if (!a.current(screen) || !a.locked()) return;
            Matcher match = CONFIRM.matcher(message);
            if (match.find()) {
                number.setText(match.group());
                status.setText("在自己的电脑上输入上方核对码。\n确认后，手机会自动打开会话列表。");
                leave.setVisibility(View.VISIBLE);
            } else status.setText(message);
        }), reason -> {
            a.lockActions(false);
            leave.setVisibility(View.GONE);
            number.setText("");
            card.setVisibility(View.GONE);
            status.setTextColor(ui.red);
            status.setText(reason);
            ui.gap(body, 20);
            ui.add(body, ui.primary("重新扫码", () -> a.scan(value -> new UiPairing(a).open(a::home, value))));
            ui.gap(body, 10);
            ui.add(body, ui.ghost("手动连接电脑", () -> new UiPairing(a).open(a::home)));
            ui.gap(body, 10);
            ui.add(body, ui.ghost("查看已连接的电脑", a::checkComputers));
            ui.add(body, ui.link("返回首页", ui.green, a::home));
        });
    }

    private void help() {
        LinearLayout panel = ui.pad(ui.col(), 18, 18);
        ui.add(panel, ui.text("Windows 和 Linux", 17, ui.ink, true));
        ui.gap(panel, 8);
        ui.add(panel, ui.small("在每台电脑上，用平时运行 Codex 的用户启动连接器。选择允许手机继续操作的项目目录。"));
        ui.gap(panel, 18);
        ui.add(panel, ui.text("远程工作机", 17, ui.ink, true));
        ui.gap(panel, 8);
        ui.add(panel, ui.small("如果 Codex 运行在 SSH 工作机上，请在那台工作机上也启动连接器，用它显示的连接串单独配对。"));
        ui.gap(panel, 18);
        ui.add(panel, ui.small("配对后，点会话列表右上角的电脑图标切换电脑。不同服务可在「已保存的服务」中切换。"));
        a.show("连接多台电脑", panel);
    }
}
