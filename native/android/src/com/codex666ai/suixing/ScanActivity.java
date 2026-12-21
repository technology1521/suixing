package com.codex666ai.suixing;

import android.Manifest;
import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.res.Configuration;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.Canvas;
import android.graphics.Paint;
import android.graphics.Path;
import android.graphics.SurfaceTexture;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.provider.Settings;
import android.view.Gravity;
import android.view.TextureView;
import android.view.View;
import android.view.WindowInsets;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.TextView;
import java.io.IOException;
import java.io.InputStream;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/** Only returns validated invitations to MainActivity. No service calls or stored camera images. */
public final class ScanActivity extends Activity implements TextureView.SurfaceTextureListener, ScanCamera.Listener {
    static final String CONNECTION = "connection";
    static final int MANUAL = RESULT_FIRST_USER;
    private static final int PERMISSION = 1, PICK_IMAGE = 2;
    private static final int DARK = 0xff10241e;
    private static final String GUIDE = "将电脑上的随行二维码放入框内";
    private final ExecutorService photos = Executors.newSingleThreadExecutor();
    private Ui ui;
    private ScanCamera camera;
    private TextureView preview;
    private TextView status, retry, settings, album;
    private boolean resumed, requested, opening, choosing, reading, finished;
    private int clockwise, previewWidth, previewHeight;
    private String pending;

    @Override public void onCreate(Bundle saved) {
        super.onCreate(saved);
        if (Build.VERSION.SDK_INT >= 33) setRecentsScreenshotEnabled(false);
        ui = new Ui(this);
        camera = new ScanCamera(this);
        LinearLayout page = ui.col();
        page.setSaveFromParentEnabled(false);
        page.setBackgroundColor(ui.paper);
        if (Build.VERSION.SDK_INT >= 30) {
            getWindow().setDecorFitsSystemWindows(false);
            page.setOnApplyWindowInsetsListener((v, insets) -> {
                android.graphics.Insets b = insets.getInsets(WindowInsets.Type.systemBars()
                        | WindowInsets.Type.displayCutout());
                v.setPadding(b.left, b.top, b.right, b.bottom);
                return insets;
            });
        }
        ui.add(page, ui.heading("扫一扫连接电脑", this::finish));
        FrameLayout finder = ui.grow(page, new FrameLayout(this));
        finder.setBackgroundColor(DARK);
        preview = new TextureView(this);
        preview.setSurfaceTextureListener(this);
        finder.addView(preview, new FrameLayout.LayoutParams(Ui.FULL, Ui.FULL, Gravity.CENTER));
        finder.addOnLayoutChangeListener((v,l,t,r,b,ol,ot,or,ob) -> fit());
        finder.addView(new GuideView(), Ui.FULL, Ui.FULL);
        status = ui.add(page, ui.pad(ui.centered(ui.text("正在打开相机…", 15, ui.ink, false)), 14, 12));
        status.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        LinearLayout actions = ui.add(page, ui.pad(ui.row(), 12, 0));
        retry = ui.grow(actions, ui.button("重试", ui.tint, ui.green, false, this::requestCamera));
        settings = ui.grow(actions, ui.link("打开设置", ui.green, this::settings));
        retry.setVisibility(View.GONE);
        settings.setVisibility(View.GONE);
        LinearLayout options = ui.add(page, ui.pad(ui.row(), 12, 6));
        album = ui.grow(options, ui.ghost("从图片识别", this::choosePicture));
        ui.gap(options, 10);
        ui.grow(options, ui.ghost("手动连接", () -> complete(null)));
        setContentView(page);
        if (saved == null && !allowed()) requestCamera();
        else if (!allowed()) explainPermission();
    }

    private boolean allowed() {
        return checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED;
    }

    private void requestCamera() {
        if (requested || choosing || reading || finished) return;
        if (allowed()) {
            stop();
            start();
        } else {
            requested = true;
            requestPermissions(new String[] {Manifest.permission.CAMERA}, PERMISSION);
        }
    }

    @Override public void onRequestPermissionsResult(int request, String[] permissions, int[] results) {
        super.onRequestPermissionsResult(request, permissions, results);
        if (request != PERMISSION || finished) return;
        requested = false;
        if (allowed()) start();
        else explainPermission();
    }

    private void explainPermission() {
        status.setText("允许使用相机即可扫码，也可选择图片或手动粘贴连接串。");
        retry.setText("重新授权");
        retry.setVisibility(View.VISIBLE);
        settings.setVisibility(shouldShowRequestPermissionRationale(Manifest.permission.CAMERA)
                ? View.GONE : View.VISIBLE);
    }

    private void settings() {
        try {
            startActivity(new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                    Uri.parse("package:" + getPackageName())));
        } catch (ActivityNotFoundException | SecurityException ignored) {
            status.setText("请在系统设置中打开随行的相机权限。");
        }
    }

    private void start() {
        if (!resumed || opening || choosing || requested || reading || finished || !allowed()
                || !preview.isAvailable() || preview.getSurfaceTexture() == null) return;
        clockwise = rotation();
        opening = true;
        retry.setVisibility(View.GONE);
        settings.setVisibility(View.GONE);
        status.setText("正在打开相机…");
        camera.open(preview.getSurfaceTexture(), clockwise);
    }

    private int rotation() { return getWindowManager().getDefaultDisplay().getRotation() * 90; }

    private void stop() {
        camera.stop();
        opening = false;
        previewWidth = previewHeight = 0;
        preview.setAlpha(0f);
    }

    @Override protected void onResume() {
        super.onResume();
        resumed = true;
        if (pending != null) {
            String address = pending;
            pending = null;
            complete(address);
        } else if (!allowed() && !choosing && !reading && !requested) explainPermission();
        else start();
    }

    @Override protected void onPause() {
        resumed = false;
        stop();
        super.onPause();
    }

    @Override protected void onDestroy() {
        finished = true;
        camera.shutdown();
        photos.shutdownNow();
        super.onDestroy();
    }

    @Override public void onConfigurationChanged(Configuration config) {
        super.onConfigurationChanged(config);
        refreshRotation();
    }

    private void refreshRotation() {
        if (opening && clockwise != rotation()) {
            stop();
            start();
        }
    }

    @Override public void onSurfaceTextureAvailable(SurfaceTexture texture, int w, int h) { start(); }
    @Override public void onSurfaceTextureSizeChanged(SurfaceTexture texture, int w, int h) { refreshRotation(); }
    @Override public void onSurfaceTextureUpdated(SurfaceTexture texture) { refreshRotation(); }
    @Override public boolean onSurfaceTextureDestroyed(SurfaceTexture texture) {
        opening = false;
        camera.detach(texture);
        return false;
    }

    @Override public void preview(int w, int h) {
        previewWidth = w;
        previewHeight = h;
        fit();
        preview.setAlpha(1f);
        status.setText(GUIDE);
    }

    // Keep the entire central square visible, exactly as cropped by QrDecoder.
    private void fit() {
        View box = (View) preview.getParent();
        int side = Math.min(box.getWidth(), box.getHeight());
        if (side <= 0 || previewWidth <= 0 || previewHeight <= 0) return;
        float scale = (float) side / Math.min(previewWidth, previewHeight);
        int w = Math.round(previewWidth * scale), h = Math.round(previewHeight * scale);
        if (preview.getLayoutParams().width != w || preview.getLayoutParams().height != h) {
            preview.setLayoutParams(new FrameLayout.LayoutParams(w, h, Gravity.CENTER));
        }
    }

    @Override public void cameraFailed() {
        stop();
        status.setText("相机暂时不可用。请关闭占用相机的应用后重试，或选择图片。");
        retry.setText("重试相机");
        retry.setVisibility(View.VISIBLE);
    }

    @Override public void found(String value) {
        if (!resumed || finished || isFinishing() || choosing || reading) return;
        if (value.isEmpty()) status.setText("请扫描随行连接器生成的配对二维码。");
        else complete(value);
    }

    private void complete(String value) {
        if (finished || isFinishing()) return;
        finished = true;
        stop();
        if (value == null) setResult(MANUAL);
        else setResult(RESULT_OK, new Intent().putExtra(CONNECTION, value));
        finish();
    }

    private void choosePicture() {
        if (choosing || reading || finished) return;
        choosing = true;
        stop();
        try {
            startActivityForResult(new Intent(Intent.ACTION_OPEN_DOCUMENT)
                    .addCategory(Intent.CATEGORY_OPENABLE).setType("image/*"), PICK_IMAGE);
        } catch (ActivityNotFoundException | SecurityException missing) {
            choosing = false;
            start();
            status.setText("无法打开图片，请尝试直接扫码或手动连接。");
        }
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (request != PICK_IMAGE || finished) return;
        choosing = false;
        Uri uri = data == null ? null : data.getData();
        if (result != RESULT_OK || uri == null || !"content".equals(uri.getScheme())) {
            start();
            return;
        }
        reading = true;
        retry.setVisibility(View.GONE);
        settings.setVisibility(View.GONE);
        ui.enable(album, false);
        status.setText("正在本机识别图片…");
        photos.execute(() -> {
            String value = fromPicture(uri);
            runOnUiThread(() -> {
                if (finished || isFinishing()) return;
                reading = false;
                ui.enable(album, true);
                if (value == null || value.isEmpty()) {
                    status.setText("图片中未找到有效配对码。请选取清晰的随行二维码。");
                    retry.setText("继续扫码");
                    retry.setVisibility(View.VISIBLE);
                } else if (resumed) complete(value);
                else pending = value;
            });
        });
    }

    private String fromPicture(Uri uri) {
        Bitmap image = null;
        try {
            BitmapFactory.Options opts = new BitmapFactory.Options();
            opts.inJustDecodeBounds = true;
            try (InputStream in = getContentResolver().openInputStream(uri)) {
                BitmapFactory.decodeStream(in, null, opts);
            }
            if (opts.outWidth < 32 || opts.outHeight < 32 ||
                    Math.max(opts.outWidth, opts.outHeight) > 65536) return null;
            opts.inJustDecodeBounds = false;
            opts.inSampleSize = 1;
            while (Math.max(opts.outWidth, opts.outHeight) / opts.inSampleSize > 2560 ||
                    (long) opts.outWidth * opts.outHeight / opts.inSampleSize / opts.inSampleSize > 2500000) {
                opts.inSampleSize *= 2;
            }
            try (InputStream in = getContentResolver().openInputStream(uri)) {
                image = BitmapFactory.decodeStream(in, null, opts);
            }
            if (image == null || (long) image.getWidth() * image.getHeight() > 2500000) return null;
            int w = image.getWidth(), h = image.getHeight();
            int[] pixels = new int[w * h];
            image.getPixels(pixels, 0, w, 0, 0, w, h);
            return QrDecoder.picture(w, h, pixels);
        } catch (IOException | RuntimeException | OutOfMemoryError ignored) {
            return null;
        } finally {
            if (image != null) image.recycle();
        }
    }

    private final class GuideView extends View {
        private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final Path mask = new Path();
        GuideView() { super(ScanActivity.this); }
        @Override protected void onDraw(Canvas canvas) {
            float x = getWidth() / 2f, y = getHeight() / 2f, d = Math.min(x, y) * .84f;
            float arm = d * .22f;
            mask.rewind();
            mask.setFillType(Path.FillType.EVEN_ODD);
            mask.addRect(0, 0, getWidth(), getHeight(), Path.Direction.CW);
            mask.addRect(x - d, y - d, x + d, y + d, Path.Direction.CW);
            paint.setColor(0x7d081511);
            canvas.drawPath(mask, paint);
            paint.setStrokeWidth(ui.dp(4));
            paint.setStrokeCap(Paint.Cap.ROUND);
            paint.setColor(0xff9bffd8);
            for (int i = 0; i < 4; ++i) {
                canvas.drawLine(x - d, y - d, x - d + arm, y - d, paint);
                canvas.drawLine(x - d, y - d, x - d, y - d + arm, paint);
                canvas.rotate(90f, x, y);
            }
        }
    }
}
