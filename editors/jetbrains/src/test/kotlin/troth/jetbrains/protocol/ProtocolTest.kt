package troth.jetbrains.protocol

import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.io.PipedInputStream
import java.io.PipedOutputStream
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.ExecutionException
import java.util.concurrent.TimeUnit
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

class JsonTest {
    @Test
    fun roundTrip() {
        val v = linkedMapOf(
            "s" to "quote \" backslash \\ newline \n tab \t control \u0001 emoji 😀 é",
            "n" to 42L, "neg" to -7L, "d" to 1.5, "t" to true, "f" to false, "z" to null,
            "a" to listOf(1L, "x", listOf<Any?>(), emptyMap<String, Any?>()),
        )
        assertEquals(v, Json.parse(Json.write(v)))
    }

    @Test
    fun readsEscapesAndSpace() {
        val m = Json.parse(" { \"a\" : \"\\u00e9\\ud83d\\ude00\\/\" , \"b\":[ 1 , 2.5e1 ] } ").obj()
        assertEquals("é😀/", m.str("a"))
        assertEquals(listOf(1L, 25.0), m?.get("b"))
    }

    @Test
    fun rejectsBrokenText() {
        for (bad in listOf("{", "[1,]", "{\"a\" 1}", "\"open", "tru", "1 2", "{\"a\":1,}")) {
            try {
                Json.parse(bad)
                fail("parsed $bad")
            } catch (_: Json.ParseException) {
            }
        }
    }
}

class FramingTest {
    @Test
    fun countsBytesNotCharacters() {
        val json = "{\"text\":\"é😀\"}"
        val bytes = Framing.encode(json)
        val header = String(bytes, Charsets.US_ASCII).substringBefore("\r\n\r\n")
        assertEquals("Content-Length: ${json.toByteArray(Charsets.UTF_8).size}", header)
        assertEquals(json, Framing.read(ByteArrayInputStream(bytes)))
    }

    @Test
    fun readsSeveralMessagesAndOtherHeaders() {
        val out = ByteArrayOutputStream()
        Framing.write(out, "{\"a\":1}")
        out.write("Content-Type: application/vscode-jsonrpc; charset=utf-8\r\ncontent-length: 7\r\n\r\n{\"b\":2}".toByteArray())
        val input = ByteArrayInputStream(out.toByteArray())
        assertEquals("{\"a\":1}", Framing.read(input))
        assertEquals("{\"b\":2}", Framing.read(input))
        assertNull(Framing.read(input)) // clean end
    }

    @Test
    fun refusesMissingLengthAndTruncation() {
        for (bad in listOf("X-Other: 1\r\n\r\n{}", "Content-Length: 10\r\n\r\n{}", "Content-Length: 2\r\n")) {
            try {
                Framing.read(ByteArrayInputStream(bad.toByteArray()))
                fail("read $bad")
            } catch (_: IOException) {
            }
        }
    }
}

class JsonRpcTest {
    /** Two connections wired back to back. */
    private fun pair(
        serverRequest: (String, Any?) -> Any?,
        clientNotes: MutableList<String> = CopyOnWriteArrayList(),
    ): Triple<JsonRpc, JsonRpc, MutableList<String>> {
        val c2s = PipedOutputStream()
        val s2c = PipedOutputStream()
        val serverIn = PipedInputStream(c2s, 1 shl 16)
        val clientIn = PipedInputStream(s2c, 1 shl 16)
        val server = JsonRpc(serverIn, s2c, onNotification = { m, _ -> }, onRequest = serverRequest).start()
        val client = JsonRpc(clientIn, c2s, onNotification = { m, _ -> clientNotes += m }, onRequest = { m, _ -> if (m == "client/registerCapability") null else throw ResponseError(-32601, "no") }).start()
        return Triple(client, server, clientNotes)
    }

    @Test
    fun requestsAnswersAndErrors() {
        val (client, server, _) = pair({ m, p ->
            when (m) {
                "echo" -> p
                "fail" -> throw ResponseError(ResponseError.REFUSED, "refused here")
                else -> throw ResponseError(ResponseError.METHOD_NOT_FOUND, m)
            }
        })
        assertEquals(mapOf("x" to 1L), client.request("echo", mapOf("x" to 1)).future.get(5, TimeUnit.SECONDS))
        try {
            client.request("fail", null).future.get(5, TimeUnit.SECONDS)
            fail()
        } catch (e: ExecutionException) {
            val c = e.cause as ResponseError
            assertEquals(ResponseError.REFUSED, c.code)
            assertEquals("refused here", c.message)
        }
        // The server's own request to the client gets an answer too.
        val reg = server.request("client/registerCapability", mapOf("registrations" to emptyList<Any>())).future.get(5, TimeUnit.SECONDS)
        assertNull(reg)
        client.close()
        server.close()
    }

    @Test
    fun closingFailsWhatWaits() {
        val (client, server, _) = pair({ _, _ -> Thread.sleep(10_000); null })
        val r = client.request("slow", null)
        client.close()
        try {
            r.future.get(5, TimeUnit.SECONDS)
            fail()
        } catch (e: ExecutionException) {
            assertTrue(e.cause is ConnectionClosed)
        }
        server.close()
    }

    @Test
    fun notificationsArrive() {
        val notes = CopyOnWriteArrayList<String>()
        val (client, server, _) = pair({ _, _ -> null }, notes)
        server.notify("troth/statusChanged", mapOf("reason" to "grants"))
        val deadline = System.currentTimeMillis() + 5000
        while (notes.isEmpty() && System.currentTimeMillis() < deadline) Thread.sleep(10)
        assertEquals(listOf("troth/statusChanged"), notes)
        client.close()
        server.close()
    }
}
