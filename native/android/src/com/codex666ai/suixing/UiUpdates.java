package com.codex666ai.suixing;

import android.app.AlertDialog;
import android.content.Intent;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.content.pm.Signature;
import android.net.Uri;
import android.os.Build;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.provider.Settings;
import android.view.View;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.TextView;
import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.util.Arrays;
import java.util.Locale;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;

/** A check can span page transitions. Never interrupt pairing or an active chat. */
final class UiUpdates {
    private final MainActivity a;
    private final Handler main = new Handler(Looper.getMainLooper());
    private final ExecutorService worker = Executors.newSingleThreadExecutor();
    private final PackageInfo installed;
    private final int signatureFlags = Build.VERSION.SDK_INT >= 28
            ? PackageManager.GET_SIGNING_CERTIFICATES : PackageManager.GET_SIGNATURES;
    private TextView button;
    private boolean banner, checking, manual, waitingForSettings;
    private long nextCheck;
    private SignedUpdate newer;
    private File pending;
    private Future<?> download;

    UiUpdates(MainActivity activity) {
        a = activity;
        try {
            installed = a.getPackageManager().getPackageInfo(a.getPackageName(), signatureFlags);
        } catch (PackageManager.NameNotFoundException e) {
            throw new IllegalStateException(e);
        }
    }

    void attach(LinearLayout parent, boolean onlyWhenNew) {
        banner = onlyWhenNew;
        button = a.ui.add(parent, a.ui.link("", a.ui.green, () -> {
            if (!available()) return;
            if (newer != null) offer(newer);
            else check(true);
        }));
        render();
        if (SystemClock.elapsedRealtime() >= nextCheck) check(false);
    }

    private boolean available() {
        return a.foreground() && !a.locked() && button != null
                && (a.dialog == null || !a.dialog.isShowing());
    }

    private void render() {
        if (button == null) return;
        button.setVisibility(banner && newer == null ? View.GONE : View.VISIBLE);
        button.setText(newer != null ? "随行 " + newer.version + " 可更新  ·  查看详情"
                : manual ? "正在检查更新…" : "检查更新  ·  " + installed.versionName);
        a.ui.enable(button, !manual);
    }

    private void check(boolean requested) {
        manual |= requested;
        render();
        if (checking) return;
        checking = true;
        worker.execute(() -> {
            try (InputStream key = a.getAssets().open("update-public.der")) {
                SignedUpdate release = SignedUpdate.check(key);
                main.post(() -> checked(release));
            } catch (Exception e) {
                main.post(() -> checked(null));
            }
        });
    }

    private void checked(SignedUpdate release) {
        if (worker.isShutdown()) return;
        nextCheck = SystemClock.elapsedRealtime() + (release == null ? 60000 : 6 * 3600000);
        checking = false;
        boolean report = manual;
        manual = false;
        if (release != null) newer = release.newerThan(installed.versionName, code(installed)) ? release : null;
        render();
        if (!report || !available()) return;
        if (release == null) a.toast("暂时无法确认最新版本，请稍后重试");
        else if (newer == null) a.toast("已是最新版本 " + installed.versionName);
        else offer(newer);
    }

    private void offer(SignedUpdate release) {
        String size = String.format(Locale.ROOT, "%.1f MB", release.size / 1048576.0);
        String message = "当前版本 " + installed.versionName + "  ·  下载 " + size;
        if (!release.notes.isEmpty()) message += "\n\n" + release.notes;
        a.dialog = new AlertDialog.Builder(a).setTitle("更新到随行 " + release.version)
                .setMessage(message)
                .setPositiveButton("下载并安装", (d, i) -> start(release))
                .setNegativeButton("稍后", null).show();
    }

    private void start(SignedUpdate release) {
        if (!a.foreground() || download != null) return;
        ProgressBar bar = new ProgressBar(a, null, android.R.attr.progressBarStyleHorizontal);
        bar.setMax(100);
        AlertDialog dialog = new AlertDialog.Builder(a).setTitle("正在下载随行 " + release.version)
                .setView(a.ui.pad(bar, 24, 16)).setNegativeButton("取消", null).create();
        a.dialog = dialog;
        dialog.setCanceledOnTouchOutside(false);
        dialog.setOnDismissListener(d -> {
            if (a.dialog == dialog && download != null) cancelDownload();
        });
        dialog.show();
        download = worker.submit(() -> {
            File apk = null;
            try (InputStream key = a.getAssets().open("update-public.der")) {
                SignedUpdate current = SignedUpdate.check(key);
                if (current.build != release.build || !current.version.equals(release.version))
                    throw new SecurityException("最新版本已变化");
                apk = UpdateProvider.create(a);
                try (FileOutputStream output = new FileOutputStream(apk)) {
                    release.download(output, percent -> main.post(() -> {
                        if (!dialog.isShowing()) return;
                        bar.setProgress(percent);
                        dialog.setTitle(percent == 100 ? "正在校验安装包…" : "正在下载  " + percent + "%");
                    }));
                }
                validate(apk, release);
                File ready = apk;
                main.post(() -> completed(dialog, ready));
            } catch (Exception e) {
                if (apk != null) apk.delete();
                main.post(() -> completed(dialog, null));
            }
        });
    }

    private void completed(AlertDialog dialog, File file) {
        if (a.dialog != dialog || !dialog.isShowing() || worker.isShutdown()) {
            if (file != null) file.delete();
            return;
        }
        download = null;
        dialog.dismiss();
        if (file == null) {
            newer = null;
            nextCheck = 0;
            render();
            if (a.foreground()) a.alert("更新未完成", "下载或校验失败，已保留当前版本。", "重新检查", () -> check(true));
            return;
        }
        pending = file;
        resume();
    }

    private static long code(PackageInfo info) {
        return Build.VERSION.SDK_INT >= 28 ? info.getLongVersionCode() : info.versionCode;
    }

    private static Signature[] signers(PackageInfo info) {
        if (Build.VERSION.SDK_INT < 28) return info.signatures;
        return info.signingInfo == null ? null : info.signingInfo.getApkContentsSigners();
    }

    private void validate(File file, SignedUpdate release) {
        PackageInfo apk = a.getPackageManager().getPackageArchiveInfo(file.getAbsolutePath(), signatureFlags);
        Signature[] trusted = signers(installed);
        if (apk == null || !a.getPackageName().equals(apk.packageName)
                || code(apk) != release.build || !release.newerThan(installed.versionName, code(installed))
                || !release.version.equals(apk.versionName) || trusted == null || trusted.length == 0
                || !Arrays.equals(trusted, signers(apk))) throw new SecurityException("安装包不匹配");
    }

    void resume() {
        if (pending == null) {
            if (button != null && SystemClock.elapsedRealtime() >= nextCheck) check(false);
            return;
        }
        if (!available()) return;
        try {
            if (!a.getPackageManager().canRequestPackageInstalls()) {
                if (waitingForSettings) {
                    discard();
                    a.toast("未授权安装，已取消更新");
                    return;
                }
                a.dialog = new AlertDialog.Builder(a).setTitle("允许随行安装更新")
                        .setMessage("请在系统设置里允许随行安装应用，返回后确认本次更新。")
                        .setPositiveButton("去设置", (d, i) -> settings())
                        .setNegativeButton("取消", (d, i) -> discard())
                        .setOnCancelListener(d -> discard()).show();
                return;
            }
            Intent install = new Intent(Intent.ACTION_VIEW).setDataAndType(UpdateProvider.uri(pending), UpdateProvider.TYPE)
                    .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
            a.startActivity(install);
            pending = null;
            waitingForSettings = false;
        } catch (RuntimeException e) {
            discard();
            a.toast("无法打开系统安装界面，请检查安装权限");
        }
    }

    private void settings() {
        try {
            waitingForSettings = true;
            a.startActivity(new Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                    Uri.parse("package:" + a.getPackageName())));
        } catch (RuntimeException e) {
            discard();
            a.toast("请在系统设置中允许随行安装应用");
        }
    }

    private void discard() {
        waitingForSettings = false;
        if (pending != null) pending.delete();
        pending = null;
    }

    private void cancelDownload() {
        if (download != null) download.cancel(true);
        download = null;
    }

    void detach() {
        button = null;
        manual = false;
        cancelDownload();
        discard();
    }

    void close() {
        detach();
        worker.shutdownNow();
        main.removeCallbacksAndMessages(null);
    }
}
