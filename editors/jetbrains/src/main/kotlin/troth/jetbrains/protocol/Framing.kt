package troth.jetbrains.protocol

import java.io.ByteArrayOutputStream
import java.io.EOFException
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.nio.charset.StandardCharsets

/**
 * LSP base protocol framing: a header block ending in an empty line, of which
 * only Content-Length matters, then that many bytes of UTF-8 JSON.
 */
object Framing {
    /** The largest message read; larger ones end the connection. */
    const val MAX_MESSAGE = 64 * 1024 * 1024

    fun encode(json: String): ByteArray {
        val body = json.toByteArray(StandardCharsets.UTF_8)
        val header = "Content-Length: ${body.size}\r\n\r\n".toByteArray(StandardCharsets.US_ASCII)
        return header + body
    }

    fun write(out: OutputStream, json: String) {
        out.write(encode(json))
        out.flush()
    }

    /** Reads one message body, or returns null at a clean end of input. */
    fun read(input: InputStream): String? {
        var length = -1
        var sawHeader = false
        while (true) {
            val line = readLine(input) ?: if (sawHeader) throw EOFException("input ended inside a header") else return null
            if (line.isEmpty()) {
                if (!sawHeader) continue // tolerate blank lines between messages
                break
            }
            sawHeader = true
            val colon = line.indexOf(':')
            if (colon > 0 && line.substring(0, colon).trim().equals("Content-Length", ignoreCase = true)) {
                length = line.substring(colon + 1).trim().toIntOrNull() ?: throw IOException("bad Content-Length")
            }
        }
        if (length < 0) throw IOException("a message has no Content-Length")
        if (length > MAX_MESSAGE) throw IOException("a message is too large")
        val body = input.readNBytes(length)
        if (body.size != length) throw EOFException("input ended inside a message")
        return String(body, StandardCharsets.UTF_8)
    }

    private fun readLine(input: InputStream): String? {
        val buf = ByteArrayOutputStream(64)
        while (true) {
            val b = input.read()
            if (b < 0) return if (buf.size() == 0) null else throw EOFException("input ended inside a header")
            if (b == '\n'.code) break
            buf.write(b)
            if (buf.size() > 8192) throw IOException("a header line is too long")
        }
        val s = buf.toString(StandardCharsets.US_ASCII)
        return if (s.endsWith("\r")) s.dropLast(1) else s
    }
}
