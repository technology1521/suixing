package com.codex666ai.suixing;

import com.google.zxing.BinaryBitmap;
import com.google.zxing.DecodeHintType;
import com.google.zxing.LuminanceSource;
import com.google.zxing.PlanarYUVLuminanceSource;
import com.google.zxing.RGBLuminanceSource;
import com.google.zxing.ReaderException;
import com.google.zxing.common.HybridBinarizer;
import com.google.zxing.qrcode.QRCodeReader;
import java.util.Collections;

/** Offline QR only. Finder patterns allow any rotation of the unmodified sensor data. */
final class QrDecoder {
    private QrDecoder() {}

    static String camera(byte[] nv21, int width, int height) {
        int side = Math.min(width, height);
        if (nv21 == null || side < 64 || nv21.length < (long) width * height) return null;
        return decode(new PlanarYUVLuminanceSource(nv21, width, height, (width - side) / 2,
                (height - side) / 2, side, side, false));
    }

    static String picture(int width, int height, int[] pixels) {
        return decode(new RGBLuminanceSource(width, height, pixels));
    }

    private static String decode(LuminanceSource source) {
        QRCodeReader reader = new QRCodeReader();
        // Some PC terminals render a light code on a dark background.
        // Retry the largest block of high-contrast rows for terminal screenshots
        // where text above or below the code interferes with finder detection.
        for (int pass = 0; pass < 6; ++pass) {
            if (pass == 2) {
                LuminanceSource crop = stripLabels(source);
                if (crop == source) pass = 4;
                else source = crop;
            }
            LuminanceSource image = pass % 2 == 0 ? source : source.invert();
            try {
                BinaryBitmap binary = new BinaryBitmap(new HybridBinarizer(image));
                String decoded = reader.decode(binary,
                        Collections.singletonMap(pass < 4 ? DecodeHintType.TRY_HARDER :
                                DecodeHintType.PURE_BARCODE, Boolean.TRUE)).getText();
                String connection = PairLink.scanned(decoded);
                return connection == null ? "" : connection;
            } catch (ReaderException | RuntimeException ignored) {
                // No readable symbol in the frame. Never log the image or decoded text.
            } finally { reader.reset(); }
        }
        return null;
    }

    private static LuminanceSource stripLabels(LuminanceSource image) {
        int w = image.getWidth(), h = image.getHeight();
        int best = 0, top = 0, start = 0;
        byte[] row = new byte[w];
        for (int y = 0; y < h; ++y) {
            row = image.getRow(y, row);
            int low = 255, high = 0;
            for (int x = 0; x < w; x += 3) {
                int light = row[x] & 255;
                low = Math.min(low, light);
                high = Math.max(high, light);
                if (high - low > 72) break;
            }
            if (high - low <= 72) {
                start = y + 1;
            } else if (y + 1 - start > best) {
                best = y + 1 - start;
                top = start;
            }
        }
        if (best < 42 || best == h) return image;
        return image.crop(0, top, w, best);
    }
}
