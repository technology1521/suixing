package com.codex666ai.suixing;

import android.graphics.ImageFormat;
import android.graphics.SurfaceTexture;
import android.hardware.Camera;
import android.os.Handler;
import android.os.HandlerThread;
import android.os.Looper;
import java.io.IOException;
import java.util.List;

/** Use the camera on one worker looper, with at most one outstanding frame.
 * A stopped camera can never deliver a result into a later preview. */
@SuppressWarnings("deprecation")
final class ScanCamera {
    interface Listener {
        void preview(int width, int height);
        void found(String value);
        void cameraFailed();
    }

    private final HandlerThread thread = new HandlerThread("suixing-qr");
    private final Handler camera;
    private final Handler ui = new Handler(Looper.getMainLooper());
    private final Listener listener;
    private volatile int generation;
    private Camera active;
    private int width, height;

    ScanCamera(Listener listener) {
        this.listener = listener;
        thread.start();
        camera = new Handler(thread.getLooper());
    }

    void open(SurfaceTexture surface, int degrees) {
        int ticket = ++generation;
        camera.post(() -> {
            release();
            if (ticket != generation) return;
            try {
                int id = cameraId();
                Camera.CameraInfo info = new Camera.CameraInfo();
                Camera.getCameraInfo(id, info);
                Camera device = active = Camera.open(id);
                Camera.Parameters p = device.getParameters();
                Camera.Size size = chooseSize(p);
                p.setPreviewSize(size.width, size.height);
                p.setPreviewFormat(ImageFormat.NV21);
                List<String> modes = p.getSupportedFocusModes();
                if (modes != null && modes.contains(Camera.Parameters.FOCUS_MODE_CONTINUOUS_PICTURE)) {
                    p.setFocusMode(Camera.Parameters.FOCUS_MODE_CONTINUOUS_PICTURE);
                } else if (modes != null && modes.contains(Camera.Parameters.FOCUS_MODE_CONTINUOUS_VIDEO)) {
                    p.setFocusMode(Camera.Parameters.FOCUS_MODE_CONTINUOUS_VIDEO);
                }
                device.setParameters(p);
                Camera.Size actual = device.getParameters().getPreviewSize();
                width = actual.width;
                height = actual.height;
                int angle = info.facing == Camera.CameraInfo.CAMERA_FACING_FRONT
                        ? (720 - info.orientation - degrees) % 360
                        : (info.orientation + 360 - degrees) % 360;
                device.setDisplayOrientation(angle);
                device.setPreviewTexture(surface);
                device.setErrorCallback((code, source) -> {
                    if (source == active) failed(ticket);
                });
                device.startPreview();
                int w = angle % 180 == 0 ? width : height;
                int h = angle % 180 == 0 ? height : width;
                ui.post(() -> {
                    if (ticket == generation) listener.preview(w, h);
                });
                if (Camera.Parameters.FOCUS_MODE_AUTO.equals(p.getFocusMode())) focus(ticket);
                next(ticket);
            } catch (IOException | RuntimeException error) {
                failed(ticket);
            }
        });
    }

    private static int cameraId() {
        Camera.CameraInfo info = new Camera.CameraInfo();
        for (int id = 0; id < Camera.getNumberOfCameras(); ++id) {
            Camera.getCameraInfo(id, info);
            if (info.facing == Camera.CameraInfo.CAMERA_FACING_BACK) return id;
        }
        return 0;
    }

    private static Camera.Size chooseSize(Camera.Parameters params) {
        Camera.Size best = params.getPreviewSize();
        List<Camera.Size> sizes = params.getSupportedPreviewSizes();
        if (sizes == null) return best;
        for (Camera.Size size : sizes) {
            if (Math.max(size.width, size.height) > 1600) continue;
            if (Math.max(best.width, best.height) > 1600 ||
                    Math.abs(Math.min(size.width, size.height) - 800) <
                    Math.abs(Math.min(best.width, best.height) - 800)) best = size;
        }
        return best;
    }

    private void focus(int ticket) {
        if (ticket != generation || active == null) return;
        try {
            active.autoFocus((ok, source) -> camera.postDelayed(() -> focus(ticket), 1800));
        } catch (RuntimeException ignored) { }
    }

    private void next(int ticket) {
        if (ticket != generation || active == null) return;
        try {
            active.setOneShotPreviewCallback((bytes, source) -> {
                if (ticket != generation || active != source) return;
                String value = QrDecoder.camera(bytes, width, height);
                if (value != null) {
                    ui.post(() -> {
                        if (ticket == generation) listener.found(value);
                    });
                }
                if (value == null || value.isEmpty()) {
                    camera.postDelayed(() -> next(ticket), value == null ? 120 : 1100);
                }
            });
        } catch (RuntimeException error) { failed(ticket); }
    }

    private void failed(int ticket) {
        release();
        ui.post(() -> {
            if (ticket == generation) listener.cameraFailed();
        });
    }

    private void release() {
        Camera device = active;
        active = null;
        if (device == null) return;
        try { device.stopPreview(); } catch (RuntimeException ignored) { }
        try { device.release(); } catch (RuntimeException ignored) { }
    }

    void stop() {
        ++generation;
        camera.post(this::release);
    }

    void detach(SurfaceTexture texture) {
        stop();
        if (!camera.post(texture::release)) texture.release();
    }

    void shutdown() {
        stop();
        thread.quitSafely();
    }
}
