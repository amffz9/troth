package troth.jetbrains.protocol

import java.io.InputStream
import java.io.OutputStream
import java.util.concurrent.CompletableFuture
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong

/** An error answer from the other side. */
class ResponseError(val code: Int, message: String) : RuntimeException(message) {
    companion object {
        const val METHOD_NOT_FOUND = -32601
        const val REQUEST_CANCELLED = -32800
        const val CONTENT_MODIFIED = -32801
        const val NOT_RUNNING = -32901
        const val REFUSED = -32902
    }
}

/** The connection ended before an answer came. */
class ConnectionClosed : RuntimeException("the Troth connection is closed")

/**
 * JSON-RPC 2.0 over LSP framing. Writes go through one thread in order, so a
 * caller on the UI thread never waits for the other process. Requests from
 * the other side get the answer of [onRequest]; notifications go to
 * [onNotification]. Both run on the reading thread and must be quick.
 */
class JsonRpc(
    private val input: InputStream,
    private val output: OutputStream,
    private val onNotification: (method: String, params: Any?) -> Unit,
    private val onRequest: (method: String, params: Any?) -> Any? = { m, _ -> throw ResponseError(ResponseError.METHOD_NOT_FOUND, "no $m") },
    private val onClose: () -> Unit = {},
    name: String = "Troth",
) {
    private val nextId = AtomicLong(1)
    private val pending = ConcurrentHashMap<Long, CompletableFuture<Any?>>()
    private val closed = AtomicBoolean(false)
    private val writer: ExecutorService = Executors.newSingleThreadExecutor { r -> Thread(r, "$name writer").apply { isDaemon = true } }
    private val reader = Thread({ readLoop() }, "$name reader").apply { isDaemon = true }

    val isClosed: Boolean get() = closed.get()

    fun start(): JsonRpc {
        reader.start()
        return this
    }

    /** Sends a request; the future fails with [ResponseError] or [ConnectionClosed]. */
    fun request(method: String, params: Any?): Request {
        val id = nextId.getAndIncrement()
        val future = CompletableFuture<Any?>()
        if (closed.get()) {
            future.completeExceptionally(ConnectionClosed())
            return Request(id, future)
        }
        pending[id] = future
        send(linkedMapOf("jsonrpc" to "2.0", "id" to id, "method" to method, "params" to params))
        return Request(id, future)
    }

    fun notify(method: String, params: Any?) {
        send(linkedMapOf("jsonrpc" to "2.0", "method" to method, "params" to params))
    }

    /** Asks the other side to give up a request; its answer still comes. */
    fun cancel(id: Long) {
        if (pending.containsKey(id)) notify("\$/cancelRequest", mapOf("id" to id))
    }

    inner class Request(val id: Long, val future: CompletableFuture<Any?>) {
        fun cancel() = this@JsonRpc.cancel(id)
    }

    private fun send(message: Map<String, Any?>) {
        if (closed.get()) return
        val json = Json.write(message)
        try {
            writer.execute {
                try {
                    Framing.write(output, json)
                } catch (_: Exception) {
                    close()
                }
            }
        } catch (_: java.util.concurrent.RejectedExecutionException) {
            // closed meanwhile
        }
    }

    private fun readLoop() {
        try {
            while (!closed.get()) {
                val text = Framing.read(input) ?: break
                val msg = try {
                    Json.parse(text).obj()
                } catch (_: Json.ParseException) {
                    null
                } ?: continue
                dispatch(msg)
            }
        } catch (_: Exception) {
            // the stream ended or broke: the connection is over
        } finally {
            close()
        }
    }

    private fun dispatch(msg: Map<String, Any?>) {
        val method = msg.str("method")
        val id = msg["id"]
        when {
            method == null && id != null -> {
                val key = (id as? Number)?.toLong() ?: (id as? String)?.toLongOrNull() ?: return
                val future = pending.remove(key) ?: return
                val error = msg.child("error")
                if (error != null) {
                    future.completeExceptionally(ResponseError(error.int("code") ?: 0, error.str("message") ?: ""))
                } else {
                    future.complete(msg["result"])
                }
            }
            method != null && id != null -> {
                val reply: Map<String, Any?> = try {
                    linkedMapOf("jsonrpc" to "2.0", "id" to id, "result" to onRequest(method, msg["params"]))
                } catch (e: ResponseError) {
                    linkedMapOf("jsonrpc" to "2.0", "id" to id, "error" to mapOf("code" to e.code, "message" to (e.message ?: "")))
                } catch (e: Exception) {
                    linkedMapOf("jsonrpc" to "2.0", "id" to id, "error" to mapOf("code" to -32603, "message" to "internal error"))
                }
                send(reply)
            }
            method != null -> try {
                onNotification(method, msg["params"])
            } catch (_: Exception) {
                // a listener's failure must not end the connection
            }
        }
    }

    /** Ends the connection: every waiting request fails with [ConnectionClosed]. */
    fun close() {
        if (!closed.compareAndSet(false, true)) return
        writer.shutdown()
        val waiting = pending.values.toList()
        pending.clear()
        waiting.forEach { it.completeExceptionally(ConnectionClosed()) }
        try {
            onClose()
        } catch (_: Exception) {
        }
    }

    /** After [close], waits until what was queued before it is written. */
    fun awaitWritten(timeoutMillis: Long = 1000) {
        writer.awaitTermination(timeoutMillis, java.util.concurrent.TimeUnit.MILLISECONDS)
    }

    /** Waits briefly until everything queued is written. For orderly shutdown and tests. */
    fun flush(timeoutMillis: Long = 1000) {
        if (closed.get()) return
        val done = CompletableFuture<Unit>()
        try {
            writer.execute { done.complete(Unit) }
            done.get(timeoutMillis, java.util.concurrent.TimeUnit.MILLISECONDS)
        } catch (_: Exception) {
        }
    }
}
