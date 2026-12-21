package com.codex666ai.suixing;

import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.view.inputmethod.EditorInfo;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.TextView;
import org.json.JSONArray;
import org.json.JSONObject;

/** One create request already includes the first message. Never replay it on reconnect. */
final class UiNewChat {
    private final MainActivity a;
    private final Ui ui;
    private final String device, draftKey;
    private TextView folder, send, notice, retry;
    private EditText input;
    private UiAttachment attachment;
    private JSONArray projects = new JSONArray();
    private String selectedPath, connectedSession = "", issue = "";
    private boolean ready, waiting;
    private int revision;

    UiNewChat(MainActivity a) {
        this.a = a;
        this.ui = a.ui;
        device = a.device.optString("id");
        draftKey = device + "/new/";
        selectedPath = a.draft(draftKey + "folder");
    }

    void open() {
        a.startPage(a::inbox);
        ui.add(a.page, ui.heading("新建会话", a::onBackPressed));
        ui.divider(a.page);
        LinearLayout body = a.body();
        ui.add(body, ui.small("当前电脑"));
        ui.gap(body, 5);
        ui.add(body, ui.text(MainActivity.name(a.device), 18, ui.ink, true));
        ui.gap(body, 18);
        ui.add(body, ui.small("项目文件夹"));
        ui.gap(body, 7);
        folder = ui.add(body, ui.ghost("", this::choose));
        folder.setGravity(Gravity.START | Gravity.CENTER_VERTICAL);
        folder.setTextSize(15);
        ui.gap(body, 10);
        notice = ui.add(body, ui.notice("", ui.soft, ui.muted));
        retry = ui.add(body, ui.link("刷新项目", ui.green, () -> {
            if (connected()) load(); else a.resync(true);
        }));
        ui.gap(body, 16);
        input = ui.add(body, ui.field("给 Codex 发消息…", InputType.TYPE_CLASS_TEXT
                | InputType.TYPE_TEXT_FLAG_MULTI_LINE, 4000));
        input.setSingleLine(false);
        input.setMinLines(4);
        input.setMaxLines(8);
        input.setGravity(Gravity.TOP | Gravity.START);
        input.setImeOptions(EditorInfo.IME_ACTION_NONE | EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING
                | EditorInfo.IME_FLAG_NO_EXTRACT_UI);
        input.setText(a.draft(draftKey));
        input.setSelection(input.length());
        ui.watch(input, s -> {
            a.saveDraft(draftKey, s);
            update();
        });
        LinearLayout footer = ui.add(a.page, ui.pad(ui.col(), 20, 12));
        attachment = new UiAttachment(a, footer, this::update);
        send = ui.add(footer, ui.primary("发送", this::submit));
        a.watchDevices(this::sync, this::load);
        load();
    }

    private boolean connected() {
        return a.linkOK && MainActivity.online(a.device) && device.equals(a.device.optString("id"));
    }

    private void sync() {
        if (a.locked()) return;
        if (!connected()) {
            ++revision;
            ready = waiting = false;
            a.dismiss();
        } else if (!a.device.optString("session").equals(connectedSession)) {
            load();
            return;
        }
        update();
    }

    private void load() {
        if (!connected() || waiting || a.locked()) { update(); return; }
        int request = ++revision;
        a.dismiss();
        ready = false;
        waiting = true;
        issue = "";
        connectedSession = a.device.optString("session");
        update();
        a.rpc(MainActivity.obj("op", "projects"), result -> {
            if (revision != request) return;
            waiting = false;
            projects = result.optJSONArray("projects");
            if (projects == null) projects = new JSONArray();
            ready = true;
            update();
        }, error -> {
            if (revision != request) return;
            waiting = false;
            issue = explain(error);
            update();
        });
    }

    private String explain(String error) {
        return error.contains("不支持") || error.contains("请求格式") || error.contains("请求无效")
                ? "请把这台电脑的随行连接器更新到 1.3.0 或更高版本，再新建会话。" : error;
    }

    private JSONObject project() {
        for (int i = 0; i < projects.length(); ++i) {
            JSONObject p = projects.optJSONObject(i);
            if (p != null && !p.optString("id").isEmpty() && selectedPath.equals(p.optString("path"))) return p;
        }
        return null;
    }

    private boolean canSend() {
        return connected() && ready && !a.locked() && !attachment.reading()
                && (attachment.hasFile() || !input.getText().toString().trim().isEmpty())
                && (selectedPath.isEmpty() || project() != null);
    }

    private void update() {
        folder.setText(selectedPath.isEmpty() ? "直接聊天   ▾" : selectedPath + "   ▾");
        String warning = a.warnings.get(draftKey);
        String status;
        if (!connected()) status = "电脑已离线，重新连接后可以发送。";
        else if (a.locked()) status = "正在新建会话…";
        else if (waiting) status = "正在读取电脑上的项目…";
        else if (!issue.isEmpty()) status = issue;
        else if (warning != null) status = warning;
        else if (!selectedPath.isEmpty() && project() == null) status = "原项目不可用，请重新选择文件夹。";
        else if (!selectedPath.isEmpty()) status = "Codex 将在这个文件夹中处理任务。";
        else if (projects.length() == 0) status = "可以直接聊天。电脑上暂时没有可选的项目。";
        else status = "直接聊天无需选目录。要处理项目文件，点上方选择文件夹。";
        notice.setText(status);
        notice.setTextColor(!connected() || !issue.isEmpty() || warning != null ? ui.red : ui.muted);
        retry.setVisibility(!a.locked() && !waiting && (!connected() || !issue.isEmpty()
                || !selectedPath.isEmpty() && project() == null) ? View.VISIBLE : View.GONE);
        ui.enable(folder, connected() && ready && !a.locked());
        input.setEnabled(!a.locked());
        attachment.update(connected() && ready && (selectedPath.isEmpty() || project() != null));
        send.setText(a.locked() ? "发送中…" : "发送");
        ui.enable(send, canSend());
    }

    private void choose() {
        if (!connected() || !ready || a.locked()) return;
        a.closeKeyboard();
        LinearLayout list = ui.pad(ui.col(), 13, 8);
        option(list, "");
        for (int i=0; i<projects.length(); ++i) {
            JSONObject p = projects.optJSONObject(i);
            if (p != null && !p.optString("id").isEmpty() && !p.optString("path").isEmpty()) {
                option(list, p.optString("path"));
            }
        }
        a.show("选择项目", list);
    }

    private void option(LinearLayout list, String path) {
        LinearLayout row = ui.add(list, ui.pad(ui.col(), 13, 13));
        String title = UiInbox.folderName(path);
        boolean selected = path.equals(selectedPath);
        ui.add(row, ui.text((selected ? "✓  " : "") + title, 16, ui.ink, true));
        ui.gap(row, 4);
        ui.add(row, ui.small(path.isEmpty() ? "不指定项目文件夹" : path));
        ui.click(row, selected ? ui.tint : ui.paper, 12, false, () -> {
            selectedPath = path;
            a.saveDraft(draftKey + "folder", path);
            a.dismiss();
            update();
        });
    }

    private void submit() {
        if (!canSend()) return;
        if (a.warnings.containsKey(draftKey)) {
            a.alert("确认再次发送？", "上次提交可能已经成功。请先在「最近」核对，避免重复新建会话。", "再次发送", this::create);
        } else create();
    }

    private void create() {
        if (!canSend()) return;
        a.closeKeyboard();
        String projectID = selectedPath.isEmpty() ? "" : project().optString("id");
        String text = input.getText().toString().trim();
        a.lockActions(true);
        update();
        a.rpc(MainActivity.obj("op", "create", "project", projectID, "text", text), attachment, result -> {
            attachment.finish(true);
            a.lockActions(false);
            a.warnings.remove(draftKey);
            a.saveDraft(draftKey, "");
            a.saveDraft(draftKey + "folder", "");
            a.query = "";
            a.archived = false;
            new UiChat(a, result.optJSONObject("thread")).open();
        }, error -> {
            attachment.finish(false);
            a.lockActions(false);
            a.warnings.put(draftKey, explain(error) + " 草稿已保留，请先在「最近」核对结果。");
            update();
        });
    }
}
