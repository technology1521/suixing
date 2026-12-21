package com.codex666ai.suixing;

import android.graphics.Color;
import android.graphics.Typeface;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.view.inputmethod.EditorInfo;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import java.util.LinkedHashMap;
import java.util.Map;
import org.json.JSONArray;
import org.json.JSONObject;



/** One conversation view. All mutating actions require live device and thread state. */
final class UiChat {
    private final MainActivity a;
    private final Ui ui;
    private final String id, key;
    private JSONObject thread;
    private TextView title, project, state, more, approval, activity;
    private LinearLayout messages, timeline;
    private ScrollView scroll;
    private UiArt send, stop;
    private EditText input;
    private UiAttachment attachment;
    private String turn = "", next = "", error = "";
    private JSONArray approvals = new JSONArray();
    private boolean canSend, readOnce, paging, reading;
    private int sequence;
    private Map<String,JSONObject> loaded = new LinkedHashMap<>();

    UiChat(MainActivity a, JSONObject thread) {
        this.a = a;
        ui = a.ui;
        this.thread = thread;
        id = thread.optString("id");
        key = a.device.optString("id") + "/" + id;
    }

    void open() {
        a.startPage(a::inbox);
        LinearLayout top = ui.add(a.page, ui.pad(ui.row(), 4, 6));
        ui.add(top, ui.iconButton("back", "返回会话列表", a::onBackPressed));
        LinearLayout heading = ui.grow(top, ui.col());
        title = ui.add(heading, ui.centered(ui.single("", 16, ui.ink, true)));
        ui.gap(heading, 4);
        project = ui.add(heading, ui.centered(ui.single("", 12, ui.muted, false)));
        ui.click(heading, Color.TRANSPARENT, 12, false, this::info);
        ui.add(top, ui.iconButton("settings", "会话信息", this::info));
        ui.divider(a.page);
        timeline = ui.pad(ui.col(), 18, 12);
        scroll = ui.grow(a.page, ui.scroll(timeline));
        scroll.setBackgroundColor(ui.surface);
        more = ui.add(timeline, ui.link("查看更早的消息", ui.green, () -> read(true)));
        more.setVisibility(View.GONE);
        messages = ui.add(timeline, ui.col());
        activity = ui.add(timeline, ui.pad(ui.small("正在读取对话…"), 2, 12));
        activity.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);

        LinearLayout footer = ui.add(a.page, ui.pad(ui.col(), 14, 9));
        footer.setBackgroundColor(ui.surface);
        state = ui.add(footer, ui.pad(ui.small(""), 2, 7));
        state.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        approval = ui.add(footer, ui.button("", ui.warn, ui.amber, false, this::review));
        attachment = new UiAttachment(a, footer, this::update);
        LinearLayout composer = ui.add(footer, ui.pad(ui.row(), 5, 5));
        composer.setBackground(ui.shape(ui.surface, 26, true));
        composer.setGravity(Gravity.BOTTOM);
        input = ui.grow(composer, ui.field("继续这段对话…", InputType.TYPE_CLASS_TEXT
                | InputType.TYPE_TEXT_FLAG_MULTI_LINE, 4000));
        input.setSingleLine(false);
        input.setMaxLines(5);
        input.setMinHeight(ui.dp(44));
        input.setImeOptions(EditorInfo.IME_FLAG_NO_EXTRACT_UI
                | EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING | EditorInfo.IME_ACTION_NONE);
        input.setGravity(Gravity.CENTER_VERTICAL | Gravity.START);
        input.setBackground(null);
        input.setText(a.draft(key));
        input.setSelection(input.length());
        ui.pad(input, 12, 8);
        int fg = ui.night ? ui.paper : Color.WHITE;
        send = ui.add(composer, ui.icon("send", fg, 44));
        stop = ui.add(composer, ui.icon("stop", fg, 44));
        send.setContentDescription("发送");
        stop.setContentDescription("停止任务");
        ui.click(send, ui.green, 25, false, this::send);
        ui.click(stop, ui.red, 25, false, this::confirmStop);
        ui.watch(input, s -> {
            a.saveDraft(key, s);
            updateSend();
        });
        scroll.addOnLayoutChangeListener((view, l, t, r, b, ol, ot, or, ob) -> {
            if (b-t < ob-ot && timeline.getHeight() - scroll.getScrollY() - (ob-ot) <= ui.dp(65)) {
                bottom();
            }
        });
        a.watchDevices(this::update, () -> read(false));
        update();
        read(false);
    }

    private boolean connected() {
        return a.linkOK && MainActivity.online(a.device);
    }

    private boolean running() { return thread.optBoolean("running"); }
    private boolean archived() { return a.archived || thread.optBoolean("archived"); }
    private boolean ready() {
        return connected() && readOnce && !a.locked() && !a.warnings.containsKey(key) && error.isEmpty();
    }

    private void updateSend() {
        ui.enable(send, ready() && canSend && !running() && !archived()
                && approvals.length() == 0 && !attachment.reading()
                && (attachment.hasFile() || !input.getText().toString().trim().isEmpty()));
    }

    private void update() {
        title.setText(MainActivity.title(thread));
        project.setText(MainActivity.name(a.device) + " · " + thread.optString("project", "Codex"));
        state.setTextColor(ui.muted);
        state.setOnClickListener(null);
        state.setClickable(false);
        String note = "";
        if (a.locked()) {
            note = "正在提交…";
        } else if (!connected()) {
            note = a.linkOK ? "电脑已离线，点这里重连。" : "网络连接中断，点这里重连。";
            state.setOnClickListener(v -> a.resync(true));
        } else if (!error.isEmpty()) {
            note = error + "   重新连接";
            state.setTextColor(ui.red);
            state.setOnClickListener(v -> a.resync(true));
        } else if (a.warnings.containsKey(key)) {
            note = a.warnings.get(key) + "  请先核对是否已执行，点此解除暂停。";
            state.setTextColor(ui.red);
            state.setOnClickListener(v -> {
                a.warnings.remove(key);
                update();
            });
        } else if (archived()) note = "已归档，请先在电脑上恢复会话。";
        else if (readOnce && running() && turn.isEmpty()) note = "电脑正在处理此会话，请等待任务完成。";
        else if (readOnce && !running() && !canSend) note = "当前只读，请在电脑连接器中允许此项目。";
        state.setText(note);
        state.setVisibility(note.isEmpty() ? View.GONE : View.VISIBLE);
        boolean owned = running() && !turn.isEmpty();
        JSONObject first = approvals.optJSONObject(0);
        approval.setVisibility(first != null && owned ? View.VISIBLE : View.GONE);
        if (first != null) {
            String label = first.optString("kind").equals("file") ? "确认文件改动" : "确认执行命令";
            approval.setText(approvals.length() > 1 ? label + "  ·  " + approvals.length() + " 项待确认" : label);
        }
        ui.enable(approval, ready());
        ui.enable(stop, ready());
        stop.setVisibility(owned ? View.VISIBLE : View.GONE);
        send.setVisibility(owned ? View.GONE : View.VISIBLE);
        input.setEnabled(!a.locked() && readOnce && !archived() && (canSend || running()));
        input.setHint(!readOnce ? "正在连接…" : running() ? "可先写下一条消息…" :
                canSend && !archived() ? "继续这段对话…" : "只读会话");
        ui.enable(more, connected() && !reading && !a.locked());
        attachment.update(ready() && canSend && !running() && !archived() && approvals.length() == 0);
        updateSend();
    }

    private void info() {
        if (a.locked()) return;
        LinearLayout body = ui.pad(ui.col(), 18, 14);
        ui.add(body, ui.text(MainActivity.title(thread), 18, ui.ink, true));
        ui.gap(body, 13);
        ui.add(body, ui.small("电脑   " + MainActivity.name(a.device)));
        ui.gap(body, 7);
        ui.add(body, ui.small("项目   " + thread.optString("project"))).setTextIsSelectable(true);
        ui.gap(body, 9);
        ui.add(body, ui.small("状态   " + (archived() ? "已归档" : running() ? "进行中" :
                canSend ? "可继续" : "只读")));
        ui.gap(body, 20);
        ui.add(body, ui.ghost("刷新对话", () -> { a.dismiss(); a.resync(true); }));
        ui.gap(body, 8);
        ui.add(body, ui.ghost("切换电脑", a::computers));
        a.show("会话信息", body);
    }

    private void read(boolean older) {
        if (reading || a.locked() || !connected() || (older && next.isEmpty())) return;
        reading = true;
        ui.enable(more, false);
        int seq = ++sequence;
        String cursor = older ? next : "";
        a.rpc(MainActivity.obj("op","read","thread",id,"cursor",cursor), data -> {
            if (sequence != seq) return;
            reading = false;
            JSONObject current = data.optJSONObject("thread");
            if (current == null || !id.equals(current.optString("id"))) {
                error = "无法识别这段对话。";
                update();
                schedule();
                return;
            }
            int previous = scroll.getScrollY();
            int height = timeline.getHeight();
            boolean follow = !readOnce || height - previous - scroll.getHeight() < ui.dp(72);
            JSONArray incoming = data.optJSONArray("messages");
            String cursorNext = data.optString("next");
            if (!older) {
                readOnce = true;
                error = "";
                thread = current;
                canSend = data.optBoolean("canSend");
                turn = data.optString("turn");
                approvals = data.optJSONArray("approvals");
                if (approvals == null) approvals = new JSONArray();
                if (!cursorNext.isEmpty() && incoming != null && incoming.length() > 0
                        && !loaded.isEmpty() && !overlap(incoming)) {
                    // A reconnect may skip more than a full page. Rebuild the
                    // window so the next older cursor still reaches every item.
                    loaded.clear();
                    messages.removeAllViews();
                    paging = false;
                }
                if (!paging) next = cursorNext;
            } else {
                paging = true;
                next = cursorNext.equals(cursor) ? "" : cursorNext;
            }
            merge(incoming, older);
            more.setVisibility(next.isEmpty() ? View.GONE : View.VISIBLE);
            if (running() && approvals.length() == 0) activity.setText("Codex 正在工作…");
            else activity.setText(loaded.isEmpty() ? "还没有消息" : "");
            activity.setVisibility(activity.length() > 0 ? View.VISIBLE : View.GONE);
            update();
            if (older) scroll.post(() -> scroll.scrollTo(0, previous + timeline.getHeight() - height));
            else if (follow) bottom();
            schedule();
        }, reason -> {
            if (seq != sequence) return;
            reading = false;
            if (older) a.toast(reason);
            else {
                error = reason;
                activity.setVisibility(View.GONE);
            }
            update();
            schedule();
        });
    }

    private boolean overlap(JSONArray array) {
        for (int i=0; i<array.length(); ++i) {
            JSONObject m = array.optJSONObject(i);
            if (m != null && loaded.containsKey(m.optString("id"))) return true;
        }
        return false;
    }

    private void schedule() {
        int seq = sequence;
        long delay = !error.isEmpty() ? 5500 : running() ? 2200 : 11000;
        a.later(delay, () -> { if (seq == sequence) read(false); });
    }

    private void bottom() {
        scroll.post(() -> scroll.scrollTo(0, Math.max(0, timeline.getHeight() - scroll.getHeight())));
    }

    private void merge(JSONArray array, boolean older) {
        if (array == null) return;
        Map<String,JSONObject> combined = new LinkedHashMap<>();
        if (!older) combined.putAll(loaded);
        boolean changed = false;
        for (int i=0; i<array.length(); ++i) {
            JSONObject m = array.optJSONObject(i);
            if (m == null || m.optString("id").isEmpty()) continue;
            String mid = m.optString("id");
            JSONObject old = loaded.get(mid);
            if (old != null && (older || (m.optString("text").equals(old.optString("text")) &&
                    m.optString("role").equals(old.optString("role"))))) continue;
            combined.put(mid,m);
            changed = true;
        }
        if (!changed) return;
        if (older) combined.putAll(loaded);
        loaded = combined;
        messages.removeAllViews();
        for (JSONObject m : loaded.values()) message(m);
    }

    private void message(JSONObject m) {
        String body = m.optString("text");
        if (body.trim().isEmpty()) return;
        String role = m.optString("role");
        switch (role) {
            case "user": {
                LinearLayout row = ui.add(messages, ui.row());
                row.setGravity(Gravity.END);
                TextView bubble = ui.pad(ui.text(body, 16, ui.ink, false), 16, 12);
                bubble.setBackground(ui.shape(ui.tint, 20, false));
                bubble.setMaxWidth(ui.dp(Math.min(565, Math.max(190,
                        a.getResources().getConfiguration().screenWidthDp - 92))));
                bubble.setTextIsSelectable(true);
                ui.add(row, bubble);
                break;
            }
            case "assistant": {
                LinearLayout row = ui.add(messages, ui.row());
                row.addView(ui.logo(22), ui.dp(22), ui.dp(22));
                ui.gap(row, 7);
                ui.add(row, ui.text("Codex", 15, ui.ink, true));
                ui.gap(messages, 9);
                TextView text = ui.add(messages, ui.text(body, 16, ui.ink, false));
                text.setLineSpacing(ui.dp(6), 1);
                text.setTextIsSelectable(true);
                break;
            }
            case "action":
                ui.add(messages, ui.notice(body, ui.soft, ui.muted));
                break;
            case "progress":
                ui.add(messages, ui.small(body)).setTextIsSelectable(true);
                break;
            case "error":
                ui.add(messages, ui.notice(body, ui.warn, ui.red));
                break;
            default: return;
        }
        ui.gap(messages, 20);
    }

    private void send() {
        if (!send.isEnabled() || !ready() || running() || !canSend || archived()) return;
        String content = input.getText().toString().trim();
        if (content.isEmpty() && !attachment.hasFile()) return;
        a.closeKeyboard();
        write(MainActivity.obj("op","send","thread",id,"text",content));
    }

    private void confirmStop() {
        if (!ready() || !running() || turn.isEmpty()) return;
        String active = turn;
        a.alert("停止任务？", "将停止「" + MainActivity.name(a.device)
                + "」上的当前任务。已完成的项目改动会保留。", "停止任务", () -> {
            if (ready() && running() && turn.equals(active)) {
                write(MainActivity.obj("op","stop","thread",id,"turn",active));
            } else a.toast("任务已变化，请核对最新进度");
        });
    }

    private void review() {
        if (!ready() || !running() || turn.isEmpty()) return;
        JSONObject item = approvals.optJSONObject(0);
        if (item == null) return;
        String kind = item.optString("kind");
        String detail = item.optString("detail");
        String token = item.optString("id");
        if (token.isEmpty() || !(kind.equals("file") || kind.equals("command"))) return;
        String active = turn;
        LinearLayout panel = ui.pad(ui.col(), 18, 18);
        ui.add(panel, ui.small("电脑   " + MainActivity.name(a.device)));
        ui.gap(panel, 5);
        ui.add(panel, ui.small("项目   " + thread.optString("project")));
        ui.gap(panel, 18);
        TextView content = ui.add(panel, ui.notice(detail.isEmpty() ? "未提供详情" : detail, ui.soft, ui.ink));
        content.setTypeface(Typeface.MONOSPACE);
        content.setTextIsSelectable(true);
        ui.gap(panel, 16);
        ui.add(panel, ui.button("拒绝", ui.surface, ui.red, true,
                () -> decide(active, token, kind, detail, false)));
        ui.gap(panel, 8);
        TextView allow = ui.add(panel, ui.primary("仅允许这一次",
                () -> decide(active, token, kind, detail, true)));
        ui.enable(allow, !detail.trim().isEmpty());
        a.show(kind.equals("file") ? "允许改动文件？" : "允许执行命令？", panel);
    }

    private void decide(String active, String token, String kind, String detail, boolean allow) {
        a.dismiss();
        JSONObject item = MainActivity.find(approvals,token);
        if (!ready() || !active.equals(turn) || item == null ||
                !item.optString("kind").equals(kind) || !item.optString("detail").equals(detail)) {
            a.toast("审批已变化，请核对最新消息");
            return;
        }
        write(MainActivity.obj("op","decide","thread",id,"turn",active,
                "approval",token,"allow",allow));
    }

    private void write(JSONObject request) {
        if (!ready()) return;
        ++sequence;
        reading = false;
        a.lockActions(true);
        update();
        boolean sending = "send".equals(request.optString("op"));
        a.rpc(request, sending ? attachment : null, result -> {
            if ("send".equals(request.optString("op"))) {
                attachment.finish(true);
                input.setText("");
                turn = result.optString("turn");
                bottom();
            }
            approvals = new JSONArray();
            canSend = false;
            a.lockActions(false);
            update();
            read(false);
        }, problem -> {
            if (sending) attachment.finish(false);
            a.warnings.put(key, problem);
            a.lockActions(false);
            update();
            read(false);
        });
    }
}
