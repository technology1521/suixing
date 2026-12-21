package com.codex666ai.suixing;

import org.json.JSONObject;

import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.URI;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.security.cert.CertificateException;
import java.security.cert.X509Certificate;
import java.util.Locale;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import javax.net.ssl.SSLContext;
import javax.net.ssl.TrustManager;
import javax.net.ssl.X509TrustManager;
import javax.net.ssl.HttpsURLConnection;
import javax.net.ssl.SSLException;

/** A single HTTPS POST attempt. Never follow a redirect or retry an uncertain action. */
final class WireHttp {
    private WireHttp() {}

    private static final Pattern FRAGMENT =
            Pattern.compile("(?:sha256=([0-9a-f]{64})(?:&code=([0-9]{12}))?|code=([0-9]{12}))");

    static final class Address {
        final String origin, site, pin, code;

        private Address(String origin, String pin, String code) {
            this.origin = origin;
            this.pin = pin;
            this.code = code == null ? "" : code;
            site = pin == null ? origin : origin + "#sha256=" + pin;
        }
    }

    static Address parse(String input) throws MobileClient.Notice {
        try {
            if (input == null || input.length() > 1024) throw new IllegalArgumentException();
            URI uri = new URI(input.trim());
            String host = uri.getHost();
            int port = uri.getPort();
            if (!"https".equalsIgnoreCase(uri.getScheme()) || host == null || host.length() > 253 ||
                    host.endsWith(".") || !host.matches("[A-Za-z0-9.-]+|\\[[0-9a-fA-F:.]+\\]") ||
                    uri.getRawUserInfo() != null || uri.getRawQuery() != null ||
                    !(uri.getRawPath().isEmpty() || "/".equals(uri.getRawPath())) ||
                    uri.getRawAuthority().endsWith(":") || port == 0 || port > 65535) {
                throw new IllegalArgumentException();
            }
            String fragment = uri.getRawFragment();
            boolean direct = fragment != null && fragment.startsWith("sha256=");
            String origin = "https://" + host.toLowerCase(Locale.ROOT) +
                    (port == -1 || (port == 443 && !direct) ? "" : ":" + port);
            if (fragment == null) return new Address(origin, null, null);
            Matcher fields = FRAGMENT.matcher(fragment);
            if (!fields.matches()) throw new IllegalArgumentException();
            return new Address(origin, fields.group(1), fields.group(3) == null ? fields.group(2) : fields.group(3));
        } catch (Exception ignored) {
            throw new MobileClient.Notice("请粘贴电脑提供的完整连接串，或输入 HTTPS 服务地址。");
        }
    }

    // A self-signed peer is trusted only for this connection and only if its
    // exact, currently valid leaf certificate matches the out-of-band pin.
    private static final class LeafPin implements X509TrustManager {
        private final byte[] expected = new byte[32];

        LeafPin(String fingerprint) {
            for (int i = 0; i < expected.length; i++) {
                expected[i] = (byte) Integer.parseInt(fingerprint.substring(i * 2, i * 2 + 2), 16);
            }
        }

        private void verify(X509Certificate leaf) throws CertificateException {
            try {
                leaf.checkValidity();
                if (MessageDigest.isEqual(expected, MessageDigest.getInstance("SHA-256").digest(leaf.getEncoded()))) {
                    return;
                }
            } catch (Exception ignored) {
                // Keep certificate details out of error strings.
            }
            throw new CertificateException("Invalid peer certificate");
        }

        @Override public void checkServerTrusted(X509Certificate[] chain, String authType)
                throws CertificateException {
            if (chain == null || chain.length == 0) throw new CertificateException("Missing peer certificate");
            verify(chain[0]);
        }

        @Override public void checkClientTrusted(X509Certificate[] chain, String authType)
                throws CertificateException {
            throw new CertificateException("Client certificates unsupported");
        }

        @Override public X509Certificate[] getAcceptedIssuers() { return new X509Certificate[0]; }

        void install(HttpsURLConnection connection) throws Exception {
            SSLContext context = SSLContext.getInstance("TLS");
            context.init(null, new TrustManager[]{this}, null);
            connection.setSSLSocketFactory(context.getSocketFactory());
            String host = connection.getURL().getHost();
            connection.setHostnameVerifier((name, session) -> {
                if (!host.equalsIgnoreCase(name)) return false;
                try {
                    verify((X509Certificate) session.getPeerCertificates()[0]);
                    return true;
                } catch (Exception ignored) { return false; }
            });
        }
    }

    static String post(String site, String endpoint, String token, JSONObject payload)
            throws MobileClient.Notice {
        HttpsURLConnection connection = null;
        try {
            Address address = parse(site);
            if (!site.equals(address.site) || !endpoint.matches("devices|claim|call|forget") ||
                    !token.matches("sx2_[0-9a-f]{64}")) {
                throw new MobileClient.Notice("连接信息无效，请重新连接服务。");
            }
            byte[] bytes = payload.toString().getBytes(StandardCharsets.UTF_8);
            if (bytes.length > 66560) throw new MobileClient.Notice("消息过长，请分段发送。");
            URL url = new URL(address.origin + "/mobile/api/" + endpoint);
            connection = (HttpsURLConnection) url.openConnection();
            if (address.pin != null) new LeafPin(address.pin).install(connection);
            connection.setInstanceFollowRedirects(false);
            connection.setUseCaches(false);
            connection.setRequestMethod("POST");
            connection.setConnectTimeout(8500);
            connection.setReadTimeout("call".equals(endpoint) ? 47000 : 12000);
            connection.setRequestProperty("Accept", "application/json");
            connection.setRequestProperty("Origin", address.origin);
            connection.setRequestProperty("Content-Type", "application/json");
            connection.setRequestProperty("Authorization", "Bearer " + token);
            connection.setDoOutput(true);
            connection.setFixedLengthStreamingMode(bytes.length);
            try (OutputStream out = connection.getOutputStream()) {
                out.write(bytes);
            }
            int status = connection.getResponseCode();
            if (status != 200) throw fail(endpoint, status);
            String content = connection.getContentType();
            if (content == null || !content.toLowerCase(Locale.ROOT).startsWith("application/json")) {
                throw new MobileClient.Notice("未收到有效的连接数据，请检查服务地址。");
            }
            int max = "call".equals(endpoint) ? (3 << 20) : (128 << 10);
            try (InputStream in = connection.getInputStream();
                 ByteArrayOutputStream output = new ByteArrayOutputStream()) {
                byte[] block = new byte[8192];
                int n;
                while ((n = in.read(block)) != -1) {
                    if (output.size() + n > max) {
                        throw new MobileClient.Notice("返回内容过大，请在电脑上查看。");
                    }
                    output.write(block, 0, n);
                }
                return new String(output.toByteArray(), StandardCharsets.UTF_8);
            }
        } catch (MobileClient.Notice known) {
            throw known;
        } catch (SSLException ignored) {
            throw new MobileClient.Notice("无法验证安全连接，请核对电脑上的证书指纹、服务地址和手机时间。");
        } catch (Exception ignored) {
            throw new MobileClient.Notice("call".equals(endpoint)
                    ? "连接中断，请刷新对话核对结果，避免重复操作。"
                    : site.contains("#sha256=")
                    ? "手机连不上电脑的内网地址。请核对电脑网卡和局域网访问权限。跨网络时，请在电脑上选择中继连接，再扫新二维码。"
                    : "暂时连不上中继。请检查手机网络和中继地址，并确认电脑连接器仍在运行。");
        } finally {
            if (connection != null) connection.disconnect();
        }
    }

    private static MobileClient.Notice fail(String endpoint, int status) {
        if (status >= 300 && status < 400) return new MobileClient.Notice("服务地址发生跳转，请使用最终 HTTPS 地址。");
        if (status == 401 || status == 403) return new MobileClient.Notice(status, "连接被拒绝，请核对电脑提供的服务地址。");
        if (status == 429) return new MobileClient.Notice("操作频繁，请稍后再试。");
        if ("claim".equals(endpoint)) {
            if (status == 404) return new MobileClient.Notice("配对码无效或已过期，请在电脑上重新启动连接器。");
            if (status == 409) return new MobileClient.Notice("设备数量已达上限，请先移除不用的设备。");
        }
        if (status == 404 || status == 409) return new MobileClient.Notice(status, "电脑已断开或重新连接，请刷新设备列表。");
        if (status == 504) return new MobileClient.Notice("电脑响应超时，请刷新会话核对结果。");
        return new MobileClient.Notice("服务暂时无法处理请求，请稍后重试。");
    }
}
