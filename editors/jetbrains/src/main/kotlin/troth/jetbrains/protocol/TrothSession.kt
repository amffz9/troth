package troth.jetbrains.protocol

import java.io.InputStream
import java.io.OutputStream
import java.util.concurrent.CompletableFuture
import java.util.concurrent.TimeUnit

/** What the plugin configures: initializationOptions and `troth/configure`. */
data class TrothOptions(
    val builders: List<Builder> = emptyList(),
    val spaceTrigger: Boolean = false,
    val fullNames: Boolean = false,
    /** The dialect of files and folders without a database, by their address. */
    val dialects: Map<String, String> = emptyMap(),
) {
    data class Builder(val method: String, val argument: Int, val kind: String)

    fun toJson(): Map<String, Any?> = linkedMapOf(
        "builders" to builders.map { linkedMapOf("method" to it.method, "argument" to it.argument, "kind" to it.kind) },
        "spaceTrigger" to spaceTrigger,
        "fullNames" to fullNames,
        "dialects" to dialects.map { (uri, dialect) -> linkedMapOf("uri" to uri, "dialect" to dialect) },
    )

    companion object {
        val KINDS = setOf("table", "columns", "condition", "raw")

        /** Reads one builder per line, as `method:argument:kind`; lines that do not fit are skipped. */
        fun parseBuilders(text: String): List<Builder> = text.lines().mapNotNull { line ->
            val parts = line.trim().split(':').map { it.trim() }
            if (parts.size != 3) return@mapNotNull null
            val arg = parts[1].toIntOrNull() ?: return@mapNotNull null
            if (parts[0].isEmpty() || arg < 0 || parts[2] !in KINDS) return@mapNotNull null
            Builder(parts[0], arg, parts[2])
        }
    }
}

data class WorkspaceFolder(val uri: String, val name: String)

/**
 * One LSP conversation with `troth editor`, independent of the IDE. Positions
 * are UTF-16, the only encoding offered (see [Positions]).
 */
class TrothSession(
    input: InputStream,
    output: OutputStream,
    private val listener: Listener,
) {
    interface Listener {
        /** `troth/statusChanged`: ask for the status again. */
        fun statusChanged(reason: String?, state: String?, message: String?)

        /** The connection ended. */
        fun closed() {}

        /** The server asked something of the client (answered already). */
        fun serverRequest(method: String) {}
    }

    /** The link state from initialize and from `troth/statusChanged`: running, not-running or restart-needed. */
    @Volatile
    var linkState: String = "not-running"
        private set

    @Volatile
    var linkMessage: String = ""
        private set

    val rpc: JsonRpc = JsonRpc(input, output, onNotification = ::notification, onRequest = ::request, onClose = { listener.closed() })

    fun start(): TrothSession {
        rpc.start()
        return this
    }

    private fun notification(method: String, params: Any?) {
        if (method == "troth/statusChanged") {
            val p = params.obj()
            p.str("state")?.let { linkState = it }
            p.str("message")?.let { linkMessage = it }
            listener.statusChanged(p.str("reason"), p.str("state"), p.str("message"))
        }
        // window/logMessage and others are ignored: nothing is logged.
    }

    private fun request(method: String, params: Any?): Any? {
        listener.serverRequest(method)
        return answer(method, params)
    }

    private fun answer(method: String, params: Any?): Any? = when (method) {
        // The proxy registers completion, hover and definition when Troth comes;
        // this client asks for them whatever the registration says.
        "client/registerCapability", "client/unregisterCapability" -> null
        "workspace/configuration" -> params.obj()?.get("items").list().map { null }
        "workspace/workspaceFolders" -> null
        "window/workDoneProgress/create" -> null
        else -> throw ResponseError(ResponseError.METHOD_NOT_FOUND, "the Troth plugin does not offer $method")
    }

    /** The names of the token types Troth colours with, in the order its answers count them; none if it does not colour. */
    @Volatile var tokenTypes: List<String> = emptyList()
        private set

    fun initialize(processId: Long, clientName: String, clientVersion: String, folders: List<WorkspaceFolder>, options: TrothOptions, timeoutMillis: Long = 15_000): Map<String, Any?>? {
        val params = linkedMapOf(
            "processId" to processId,
            "clientInfo" to linkedMapOf("name" to clientName, "version" to clientVersion),
            "rootUri" to folders.firstOrNull()?.uri,
            "workspaceFolders" to folders.map { linkedMapOf("uri" to it.uri, "name" to it.name) },
            "capabilities" to linkedMapOf(
                "general" to linkedMapOf("positionEncodings" to listOf("utf-16")),
                "textDocument" to linkedMapOf(
                    "synchronization" to linkedMapOf("dynamicRegistration" to false, "didSave" to false),
                    "completion" to linkedMapOf("dynamicRegistration" to true, "completionItem" to linkedMapOf("snippetSupport" to false, "labelDetailsSupport" to true)),
                    "hover" to linkedMapOf("dynamicRegistration" to true, "contentFormat" to listOf("markdown", "plaintext")),
                    "definition" to linkedMapOf("dynamicRegistration" to true),
                    "semanticTokens" to linkedMapOf("dynamicRegistration" to false, "requests" to linkedMapOf("full" to true),
                        "formats" to listOf("relative"), "multilineTokenSupport" to false, "overlappingTokenSupport" to false),
                    "codeAction" to linkedMapOf("dynamicRegistration" to false,
                        "codeActionLiteralSupport" to mapOf("codeActionKind" to mapOf("valueSet" to listOf(StarEdit.KIND)))),
                ),
                "workspace" to linkedMapOf("workspaceFolders" to true),
            ),
            "initializationOptions" to options.toJson(),
        )
        val result = rpc.request("initialize", params).future.get(timeoutMillis, TimeUnit.MILLISECONDS).obj()
        tokenTypes = result.child("capabilities").child("semanticTokensProvider").child("legend")?.get("tokenTypes").list().filterIsInstance<String>()
        val troth = result.child("troth")
        troth.str("state")?.let { linkState = it }
        troth.str("message")?.let { linkMessage = it }
        rpc.notify("initialized", emptyMap<String, Any?>())
        return result
    }

    // --- documents -----------------------------------------------------------

    fun didOpen(uri: String, languageId: String, version: Int, text: String) =
        rpc.notify("textDocument/didOpen", mapOf("textDocument" to linkedMapOf("uri" to uri, "languageId" to languageId, "version" to version, "text" to text)))

    fun didChange(uri: String, version: Int, range: Range?, text: String) =
        rpc.notify("textDocument/didChange", linkedMapOf(
            "textDocument" to linkedMapOf("uri" to uri, "version" to version),
            "contentChanges" to listOf(if (range == null) mapOf("text" to text) else linkedMapOf("range" to range.toJson(), "text" to text)),
        ))

    fun didClose(uri: String) = rpc.notify("textDocument/didClose", mapOf("textDocument" to mapOf("uri" to uri)))

    fun foldersChanged(added: List<WorkspaceFolder>, removed: List<WorkspaceFolder>) =
        rpc.notify("workspace/didChangeWorkspaceFolders", mapOf("event" to linkedMapOf(
            "added" to added.map { linkedMapOf("uri" to it.uri, "name" to it.name) },
            "removed" to removed.map { linkedMapOf("uri" to it.uri, "name" to it.name) },
        )))

    /** `troth/rules`: the saved `.troth/scope.toml` of a folder, or null when there is none. */
    fun rules(rootUri: String, text: String?) = rpc.notify("troth/rules", linkedMapOf("rootUri" to rootUri, "text" to text))

    fun configure(options: TrothOptions): CompletableFuture<Any?> = rpc.request("troth/configure", options.toJson()).future

    // --- requests ------------------------------------------------------------

    private fun at(uri: String, p: Position) = linkedMapOf("textDocument" to mapOf("uri" to uri), "position" to p.toJson())

    fun completion(uri: String, p: Position, invoked: Boolean): JsonRpc.Request =
        rpc.request("textDocument/completion", at(uri, p) + mapOf("context" to if (invoked) mapOf("triggerKind" to 1) else mapOf("triggerKind" to 2, "triggerCharacter" to ".")))

    /** The colours of the SQL in a document, to read with [SemanticTokens] and [tokenTypes]. */
    fun semanticTokens(uri: String): JsonRpc.Request = rpc.request("textDocument/semanticTokens/full", mapOf("textDocument" to mapOf("uri" to uri)))

    /** `textDocument/diagnostic`: the names of the document that its database does not have ([Diagnostics]). */
    fun diagnostics(uri: String): JsonRpc.Request = rpc.request("textDocument/diagnostic", mapOf("textDocument" to mapOf("uri" to uri)))

    /** `textDocument/codeAction` at a caret: how to write the `*` there out as column names ([StarEdit]). */
    fun writeStarOut(uri: String, caret: Position): JsonRpc.Request = rpc.request("textDocument/codeAction", linkedMapOf(
        "textDocument" to mapOf("uri" to uri),
        "range" to Range(caret, caret).toJson(),
        "context" to linkedMapOf("diagnostics" to emptyList<Any>(), "only" to listOf(StarEdit.KIND)),
    ))

    fun hover(uri: String, p: Position): JsonRpc.Request = rpc.request("textDocument/hover", at(uri, p))

    fun definition(uri: String, p: Position): JsonRpc.Request = rpc.request("textDocument/definition", at(uri, p))

    /**
     * `troth/startProgram`: the proxy starts the Troth program, which it can
     * find and the plugin cannot. Answers `{"started", "reason"}`
     * (internal/editor/link/start.go); an older proxy answers an error.
     */
    fun startProgram(): JsonRpc.Request = rpc.request("troth/startProgram", emptyMap<String, Any?>())

    fun status(uri: String): JsonRpc.Request = rpc.request("troth/status", mapOf("textDocument" to mapOf("uri" to uri)))

    /** The status of a folder as a whole. A Troth that knows only files answers `unsupported` or an error. */
    fun statusOfFolder(rootUri: String): JsonRpc.Request = rpc.request("troth/status", mapOf("rootUri" to rootUri))

    /** As [explainTarget], for a folder as a whole. */
    fun explainFolder(rootUri: String): JsonRpc.Request = rpc.request("troth/explainTarget", mapOf("rootUri" to rootUri))

    fun explainTarget(uri: String): JsonRpc.Request = rpc.request("troth/explainTarget", mapOf("textDocument" to mapOf("uri" to uri)))

    fun requestBindingForRoot(rootUri: String): JsonRpc.Request = rpc.request("troth/requestBinding", mapOf("rootUri" to rootUri))

    fun requestBindingForFile(uri: String): JsonRpc.Request = rpc.request("troth/requestBinding", mapOf("textDocument" to mapOf("uri" to uri)))

    /** Asks for a database for files and folders of one project folder, together. */
    fun requestBindingForPaths(paths: List<PathParam>): JsonRpc.Request = rpc.request("troth/requestBinding", mapOf("paths" to paths.map { it.toJson() }))

    /** The databases approved for the project folder that holds [paths]. */
    fun choices(paths: List<PathParam>): JsonRpc.Request = rpc.request("troth/choices", mapOf("paths" to paths.map { it.toJson() }))

    /** Gives [paths] the approved database with the id [choice], or with "" takes their own choice away. */
    fun choose(paths: List<PathParam>, choice: String): JsonRpc.Request =
        rpc.request("troth/choose", linkedMapOf("paths" to paths.map { it.toJson() }, "choice" to choice))

    /** The rule file [text] (null for none) with one more rule, that gives [path] the [alias]. Writes nothing. */
    fun shareRule(path: PathParam, alias: String, text: String?): JsonRpc.Request =
        rpc.request("troth/shareRule", linkedMapOf("path" to path.toJson(), "alias" to alias, "text" to text))

    /**
     * `troth/disconnectFolder` `{"rootUri"}`: ends the folder's grant and its
     * waiting requests. Not in internal/editor/README.md yet; a Troth without
     * it answers -32601 (method not found).
     */
    fun disconnectFolder(rootUri: String): JsonRpc.Request = rpc.request("troth/disconnectFolder", mapOf("rootUri" to rootUri))

    fun objectText(trothUri: String): JsonRpc.Request = rpc.request("troth/objectText", mapOf("uri" to trothUri))

    fun openObjectInTroth(trothUri: String): JsonRpc.Request = rpc.request("troth/openInTroth", mapOf("uri" to trothUri))

    /** Brings Troth's window forward at Settings, Editors, where the folder's approval is. */
    fun openFolderInTroth(rootUri: String): JsonRpc.Request = rpc.request("troth/openInTroth", mapOf("rootUri" to rootUri))

    fun openInTroth(uri: String, p: Position): JsonRpc.Request = rpc.request("troth/openInTroth", at(uri, p))

    fun previewStatement(uri: String, range: Range?, position: Position?, show: Boolean): JsonRpc.Request {
        val params = linkedMapOf<String, Any?>("textDocument" to mapOf("uri" to uri), "show" to show)
        if (range != null) params["range"] = range.toJson() else if (position != null) params["position"] = position.toJson()
        return rpc.request("troth/previewStatement", params)
    }

    /** Ends the conversation politely, then closes it. */
    fun shutdown(timeoutMillis: Long = 1500) {
        if (rpc.isClosed) return
        try {
            rpc.request("shutdown", null).future.get(timeoutMillis, TimeUnit.MILLISECONDS)
        } catch (_: Exception) {
        }
        rpc.notify("exit", null)
        rpc.flush(timeoutMillis)
        rpc.close()
    }
}

/** File URIs as the server reads them (internal/editor/lsp/uri.go placeOf). */
object FileUris {
    /**
     * The URI of a path as IntelliJ writes it: forward slashes, a drive
     * letter (`F:/dir/a.php`), a UNC path (`//wsl.localhost/Ubuntu/home`) or
     * a POSIX path.
     */
    fun fromPath(path: String): String {
        val p = path.replace('\\', '/')
        return if (p.startsWith("//")) {
            val rest = p.removePrefix("//")
            val host = rest.substringBefore('/')
            val tail = "/" + rest.substringAfter('/', "")
            java.net.URI("file", host, tail, null).toASCIIString()
        } else {
            val abs = if (p.startsWith("/")) p else "/$p"
            java.net.URI("file", "", abs, null).toASCIIString()
        }
    }
}
