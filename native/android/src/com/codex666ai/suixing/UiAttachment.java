package com.codex666ai.suixing;

import android.content.ContentResolver;
import android.database.Cursor;
import android.net.Uri;
import android.provider.OpenableColumns;
import android.text.TextUtils;
import android.text.format.Formatter;
import android.view.View;
import android.widget.LinearLayout;
import android.widget.TextView;

import org.json.JSONObject;
import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.util.concurrent.Callable;
import java.util.concurrent.atomic.AtomicBoolean;

/** A selection lives only on its original screen. No network calls until Send. */
final class UiAttachment {
    private final MainActivity a;
    private final Runnable changed;
    private final LinearLayout bar;
    private final TextView add, name, status, action;
    private final String device;
    private MobileClient.Attachment file;
    private boolean reading, available;
    private AtomicBoolean cancellation;

    UiAttachment(MainActivity a, LinearLayout parent, Runnable changed) {
        this.a = a;
        this.changed = changed;
        device = a.device.optString("id");
        Ui ui = a.ui;
        bar = ui.add(parent, ui.row());
        add = ui.add(bar, ui.link("＋ 添加文件", ui.green, this::choose));
        LinearLayout details = ui.grow(bar, ui.col());
        name = ui.add(details, ui.single("", 14, ui.ink, true));
        name.setEllipsize(TextUtils.TruncateAt.MIDDLE);
        status = ui.add(details, ui.text("每次 1 个，最大 10 MB", 12, ui.muted, false));
        action = ui.add(bar, ui.link("移除", ui.red, this::remove));
        update(false);
    }

    void update(boolean allowed) {
        available = allowed && !a.demo && !a.locked();
        bar.setVisibility(!a.demo && (allowed || file != null || reading) ? View.VISIBLE : View.GONE);
        add.setVisibility(file == null && !reading ? View.VISIBLE : View.GONE);
        name.setVisibility(file != null ? View.VISIBLE : View.GONE);
        action.setVisibility(file != null ? View.VISIBLE : View.GONE);
        a.ui.enable(add, available && !reading);
        if (cancellation == null) {
            a.ui.enable(action, !a.locked());
            action.setText("移除");
            name.setText(file == null ? "" : file.name);
            status.setText(reading ? "正在读取文件…" : file == null ? "每次 1 个，最大 10 MB"
                    : Formatter.formatShortFileSize(a, file.bytes.length) + " · 随消息发给电脑");
        }
    }

    boolean hasFile() { return file != null; }
    boolean reading() { return reading; }

    private void choose() {
        if (!available || reading || a.locked()) return;
        a.pickFile(uri -> {
            if (!available || a.locked() || !device.equals(a.device.optString("id"))) return;
            reading = true;
            changed.run();
            a.run(() -> read(a.getContentResolver(), uri), data -> {
                reading = false;
                file = data;
                changed.run();
            }, problem -> {
                reading = false;
                changed.run();
                a.toast(problem);
            });
        });
    }

    private static MobileClient.Attachment read(ContentResolver resolver, Uri uri) throws MobileClient.Notice {
        String[] fields = {OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE};
        try {
            String label = null;
            try (Cursor c = resolver.query(uri, fields, null, null, null)) {
                if (c != null && c.moveToFirst()) {
                    int name = c.getColumnIndex(fields[0]), size = c.getColumnIndex(fields[1]);
                    if (name >= 0) label = c.getString(name);
                    if (size >= 0 && c.getLong(size) > MobileClient.Attachment.LIMIT)
                        throw new MobileClient.Notice("请选择不超过 10 MB 的文件。");
                }
            }
            try (InputStream in = resolver.openInputStream(uri)) {
                if (in == null) throw new MobileClient.Notice("无法读取这个文件。");
                ByteArrayOutputStream output = new ByteArrayOutputStream();
                byte[] buffer = new byte[32768];
                for (int n; (n = in.read(buffer)) != -1;) {
                    if (Thread.currentThread().isInterrupted()) throw new InterruptedException();
                    if (output.size() + n > MobileClient.Attachment.LIMIT)
                        throw new MobileClient.Notice("请选择不超过 10 MB 的文件。");
                    output.write(buffer, 0, n);
                }
                return new MobileClient.Attachment(label == null ? "attachment" : label, output.toByteArray());
            }
        } catch (MobileClient.Notice reason) {
            throw reason;
        } catch (Exception ignored) {
            throw new MobileClient.Notice("无法读取这个文件，请重新选择。");
        }
    }

    private void remove() {
        if (cancellation != null) {
            cancellation.set(true);
            status.setText("正在取消…");
            a.ui.enable(action, false);
        } else if (!a.locked()) {
            file = null;
            changed.run();
        }
    }

    Callable<JSONObject> prepare(String id, String session, JSONObject request) {
        int page = a.generation();
        MobileClient.Attachment selected = file;
        AtomicBoolean token = new AtomicBoolean();
        cancellation = token;
        status.setText("上传中 0%");
        action.setText("取消上传");
        a.ui.enable(action, true);
        return () -> {
            if (!device.equals(id)) throw new MobileClient.Notice("电脑已切换，请重新选择文件。");
            return a.client.sendAttachment(id, session, request, selected, percent -> a.main.post(() -> {
                if (!a.current(page) || cancellation != token || token.get()) return;
                status.setText(percent == 100 ? "上传完成，正在发送…" : "上传中 " + percent + "%");
                if (percent == 100) a.ui.enable(action, false);
            }), token);
        };
    }

    void finish(boolean sent) {
        cancellation = null;
        if (sent) file = null;
    }
}
