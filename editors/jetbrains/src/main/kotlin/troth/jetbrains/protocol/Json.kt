package troth.jetbrains.protocol

/**
 * A small JSON reader and writer, so the plugin needs no library beyond the
 * platform. Objects read as [Map] (insertion ordered), arrays as [List],
 * numbers as [Long] when integral and [Double] otherwise.
 */
object Json {
    class ParseException(message: String) : RuntimeException(message)

    fun parse(text: String): Any? {
        val p = Parser(text)
        p.skipSpace()
        val v = p.value()
        p.skipSpace()
        if (p.i != text.length) throw ParseException("trailing text at ${p.i}")
        return v
    }

    fun write(value: Any?): String = StringBuilder().also { write(value, it) }.toString()

    fun write(value: Any?, out: StringBuilder) {
        when (value) {
            null, Unit -> out.append("null")
            is String -> quote(value, out)
            is Boolean -> out.append(value)
            is Int, is Long, is Short, is Byte -> out.append(value.toString())
            is Double -> if (value.isFinite() && value == Math.floor(value) && Math.abs(value) < 1e15) out.append(value.toLong()) else out.append(value)
            is Float -> write(value.toDouble(), out)
            is Number -> out.append(value.toString())
            is Map<*, *> -> {
                out.append('{')
                var first = true
                for ((k, v) in value) {
                    if (!first) out.append(',')
                    first = false
                    quote(k.toString(), out)
                    out.append(':')
                    write(v, out)
                }
                out.append('}')
            }
            is Iterable<*> -> {
                out.append('[')
                var first = true
                for (v in value) {
                    if (!first) out.append(',')
                    first = false
                    write(v, out)
                }
                out.append(']')
            }
            is Array<*> -> write(value.asList(), out)
            is RawJson -> out.append(value.text)
            else -> quote(value.toString(), out)
        }
    }

    private fun quote(s: String, out: StringBuilder) {
        out.append('"')
        for (c in s) {
            when (c) {
                '"' -> out.append("\\\"")
                '\\' -> out.append("\\\\")
                '\n' -> out.append("\\n")
                '\r' -> out.append("\\r")
                '\t' -> out.append("\\t")
                '\b' -> out.append("\\b")
                '\u000C' -> out.append("\\f")
                else -> if (c < ' ' || c == '\u2028' || c == '\u2029') {
                    out.append("\\u").append(String.format("%04x", c.code))
                } else {
                    out.append(c)
                }
            }
        }
        out.append('"')
    }

    private class Parser(val s: String) {
        var i = 0

        fun skipSpace() {
            while (i < s.length && (s[i] == ' ' || s[i] == '\n' || s[i] == '\r' || s[i] == '\t')) i++
        }

        fun value(): Any? {
            if (i >= s.length) throw ParseException("unexpected end")
            return when (val c = s[i]) {
                '{' -> obj()
                '[' -> arr()
                '"' -> str()
                't' -> lit("true", true)
                'f' -> lit("false", false)
                'n' -> lit("null", null)
                else -> if (c == '-' || c in '0'..'9') num() else throw ParseException("unexpected '$c' at $i")
            }
        }

        private fun lit(word: String, v: Any?): Any? {
            if (!s.startsWith(word, i)) throw ParseException("bad literal at $i")
            i += word.length
            return v
        }

        private fun obj(): Map<String, Any?> {
            val m = LinkedHashMap<String, Any?>()
            i++
            skipSpace()
            if (i < s.length && s[i] == '}') {
                i++
                return m
            }
            while (true) {
                skipSpace()
                if (i >= s.length || s[i] != '"') throw ParseException("expected a key at $i")
                val k = str()
                skipSpace()
                if (i >= s.length || s[i] != ':') throw ParseException("expected ':' at $i")
                i++
                skipSpace()
                m[k] = value()
                skipSpace()
                if (i >= s.length) throw ParseException("unexpected end")
                when (s[i++]) {
                    ',' -> continue
                    '}' -> return m
                    else -> throw ParseException("expected ',' or '}' at ${i - 1}")
                }
            }
        }

        private fun arr(): List<Any?> {
            val l = ArrayList<Any?>()
            i++
            skipSpace()
            if (i < s.length && s[i] == ']') {
                i++
                return l
            }
            while (true) {
                skipSpace()
                l.add(value())
                skipSpace()
                if (i >= s.length) throw ParseException("unexpected end")
                when (s[i++]) {
                    ',' -> continue
                    ']' -> return l
                    else -> throw ParseException("expected ',' or ']' at ${i - 1}")
                }
            }
        }

        private fun str(): String {
            i++ // opening quote
            val b = StringBuilder()
            while (true) {
                if (i >= s.length) throw ParseException("unterminated string")
                val c = s[i++]
                when (c) {
                    '"' -> return b.toString()
                    '\\' -> {
                        if (i >= s.length) throw ParseException("unterminated escape")
                        when (val e = s[i++]) {
                            '"' -> b.append('"')
                            '\\' -> b.append('\\')
                            '/' -> b.append('/')
                            'b' -> b.append('\b')
                            'f' -> b.append('\u000C')
                            'n' -> b.append('\n')
                            'r' -> b.append('\r')
                            't' -> b.append('\t')
                            'u' -> {
                                if (i + 4 > s.length) throw ParseException("bad \\u escape")
                                b.append(s.substring(i, i + 4).toInt(16).toChar())
                                i += 4
                            }
                            else -> throw ParseException("bad escape '\\$e'")
                        }
                    }
                    else -> b.append(c)
                }
            }
        }

        private fun num(): Number {
            val start = i
            if (s[i] == '-') i++
            while (i < s.length && s[i] in '0'..'9') i++
            var fractional = false
            if (i < s.length && s[i] == '.') {
                fractional = true
                i++
                while (i < s.length && s[i] in '0'..'9') i++
            }
            if (i < s.length && (s[i] == 'e' || s[i] == 'E')) {
                fractional = true
                i++
                if (i < s.length && (s[i] == '+' || s[i] == '-')) i++
                while (i < s.length && s[i] in '0'..'9') i++
            }
            val t = s.substring(start, i)
            if (t == "-" || t.isEmpty()) throw ParseException("bad number at $start")
            return if (fractional) t.toDouble() else t.toLongOrNull() ?: t.toDouble()
        }
    }
}

/** Text that is already JSON, written as it is. */
class RawJson(val text: String)

// Typed access to parsed JSON.
@Suppress("UNCHECKED_CAST")
fun Any?.obj(): Map<String, Any?>? = this as? Map<String, Any?>

fun Any?.list(): List<Any?> = this as? List<Any?> ?: emptyList()

fun Map<String, Any?>?.str(key: String): String? = this?.get(key) as? String

fun Map<String, Any?>?.int(key: String): Int? = (this?.get(key) as? Number)?.toInt()

fun Map<String, Any?>?.bool(key: String): Boolean = this?.get(key) as? Boolean ?: false

fun Map<String, Any?>?.child(key: String): Map<String, Any?>? = this?.get(key).obj()
