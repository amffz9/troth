package troth.jetbrains.stub

import java.io.File
import java.io.PrintStream
import java.util.concurrent.CountDownLatch
import kotlin.system.exitProcess
import troth.jetbrains.protocol.JsonRpc
import troth.jetbrains.protocol.Position
import troth.jetbrains.protocol.Positions
import troth.jetbrains.protocol.Range
import troth.jetbrains.protocol.ResponseError
import troth.jetbrains.protocol.child
import troth.jetbrains.protocol.int
import troth.jetbrains.protocol.list
import troth.jetbrains.protocol.obj
import troth.jetbrains.protocol.str

/**
 * The experiment stub of design/editor-plugins.md: a language server that
 * returns a distinctive column and records request types and positions
 * without any source text. Run as its own process:
 *
 *     java -cp <classes> troth.jetbrains.stub.StubServerKt <log file>
 *
 * The log has one line per message: the method, then the position or the
 * lengths involved. Text is held in memory only, to find the word before the
 * cursor, as Troth does.
 */
private val docs = HashMap<String, String>()
private val versions = HashMap<String, Int>()
private lateinit var log: PrintStream
private var completionDelay = 0L
private var linkState = "running"
private var isOld = false

const val STUB_COLUMN = "TrothStubColumn"

/** A name the stub warns of, wherever it stands. */
const val STUB_WRONG = "TrothStubWrong"

/** What the stub writes for a *. */
const val STUB_COLUMNS = "Id, Total"
const val STUB_DOLLAR = "Total\$"
val STUB_TOKEN_TYPES = listOf("string", "keyword")
const val STUB_OBJECT = "troth://object/p1/d1/dbo/Orders"

fun main(args: Array<String>) {
    log = PrintStream(File(args.getOrElse(0) { "stub.log" }).outputStream(), true, "UTF-8")
    // "old": a Troth that knows neither the status of a folder nor how to write a * out.
    isOld = "old" in args
    // "delay=<ms>": answer completion and code actions late, to show that late answers are dropped.
    args.drop(1).firstOrNull { it.startsWith("delay=") }?.let { completionDelay = it.removePrefix("delay=").toLong() }
    // "state=<state>": what the link says of Troth, such as not-running.
    args.drop(1).firstOrNull { it.startsWith("state=") }?.let { linkState = it.removePrefix("state=") }
    val done = CountDownLatch(1)
    val out = System.out
    System.setOut(System.err) // nothing but LSP on standard output
    lateinit var rpc: JsonRpc
    rpc = JsonRpc(System.`in`, out, onNotification = { m, p -> notification(m, p, done) }, onRequest = { m, p -> request(m, p) }, onClose = { done.countDown() }, name = "stub")
    rpc.start()
    done.await()
    rpc.close()
    rpc.awaitWritten()
    exitProcess(0)
}

private fun record(line: String) = synchronized(log) { log.println(line) }

private fun posOf(params: Any?): Pair<String, Position>? {
    val p = params.obj() ?: return null
    val uri = p.child("textDocument").str("uri") ?: return null
    val pos = Position.fromJson(p["position"]) ?: return null
    return uri to pos
}

private fun notification(method: String, params: Any?, done: CountDownLatch) {
    val p = params.obj()
    when (method) {
        "textDocument/didOpen" -> {
            val d = p.child("textDocument")
            val text = d.str("text") ?: ""
            docs[d.str("uri") ?: ""] = text
            versions[d.str("uri") ?: ""] = d.int("version") ?: 0
            record("$method lang=${d.str("languageId")} version=${d.int("version")} length=${text.length} crs=${text.count { it == '\r' }}")
        }
        "textDocument/didChange" -> {
            val d = p.child("textDocument")
            val uri = d.str("uri") ?: ""
            var text = docs[uri] ?: ""
            for (c in p?.get("contentChanges").list()) {
                val ch = c.obj() ?: continue
                val r = Range.fromJson(ch["range"])
                val t = ch.str("text") ?: ""
                text = if (r == null) t else text.substring(0, Positions.offsetOf(text, r.start)) + t + text.substring(Positions.offsetOf(text, r.end))
                record("$method version=${d.int("version")} range=${r?.let { "${it.start.line}:${it.start.character}-${it.end.line}:${it.end.character}" }} inserted=${t.length}")
            }
            docs[uri] = text
            versions[uri] = d.int("version") ?: 0
        }
        "textDocument/didClose" -> {
            docs.remove(p.child("textDocument").str("uri"))
            record(method)
        }
        "troth/rules" -> record("$method text=${p.str("text")?.length ?: "null"}")
        "exit" -> {
            record(method)
            done.countDown()
        }
        else -> record(method)
    }
}

private fun request(method: String, params: Any?): Any? {
    val at = posOf(params)
    if (method == "initialize") {
        // The client's capabilities that Troth's proxy reads; never any text.
        val caps = params.obj().child("capabilities")
        val td = caps.child("textDocument")
        record("initialize encodings=${caps.child("general")?.get("positionEncodings")} dynamicCompletion=${td.child("completion")?.get("dynamicRegistration")} dynamicHover=${td.child("hover")?.get("dynamicRegistration")} dynamicDefinition=${td.child("definition")?.get("dynamicRegistration")}")
        return request0(method, params, at)
    }
    record(if (at != null) "$method ${at.second.line}:${at.second.character}" else method)
    return request0(method, params, at)
}

private fun request0(method: String, params: Any?, at: Pair<String, Position>?): Any? {
    return when (method) {
        "initialize" -> mapOf(
            "capabilities" to mapOf(
                "positionEncoding" to "utf-16",
                "textDocumentSync" to mapOf("openClose" to true, "change" to 2),
                "completionProvider" to mapOf("triggerCharacters" to listOf("."), "resolveProvider" to true),
                "hoverProvider" to true,
                "definitionProvider" to true,
                "semanticTokensProvider" to mapOf("legend" to mapOf("tokenTypes" to STUB_TOKEN_TYPES, "tokenModifiers" to emptyList<String>()), "full" to true),
            ),
            "serverInfo" to mapOf("name" to "troth-stub"),
            "troth" to mapOf("state" to linkState, "message" to "stub"),
        )
        "shutdown" -> null
        "textDocument/semanticTokens/full" -> mapOf("data" to keywordTokens(docs[params.obj().child("textDocument").str("uri")] ?: ""))
        "textDocument/diagnostic" -> mapOf("kind" to "full", "items" to wrongNames(docs[params.obj().child("textDocument").str("uri")] ?: ""))
        "textDocument/completion" -> completion(at)
        "completionItem/resolve" -> params
        "textDocument/hover" -> if (wordAt(at) == STUB_COLUMN) {
            mapOf("contents" to mapOf("kind" to "markdown", "value" to "**$STUB_COLUMN** `int` · column of Stub.dbo.Orders"))
        } else null
        "textDocument/definition" -> if (wordAt(at) in setOf(STUB_COLUMN, "Orders")) listOf(mapOf("uri" to STUB_OBJECT, "range" to Range(Position(0, 0), Position(0, 0)).toJson())) else null
        "troth/objectText" -> mapOf("uri" to params.obj().str("uri"), "languageId" to "plaintext", "text" to "Stub.dbo.Orders (table)\n  $STUB_COLUMN  int\n  PlacedAt  datetime2\n")
        "textDocument/codeAction" -> starWrittenOut(params)
        "troth/status" -> params.obj().str("rootUri")?.let(::statusOfFolder) ?: status()
        "troth/explainTarget" -> status() + mapOf("candidates" to listOf(mapOf("source" to "folder", "won" to true, "reason" to "the folder default")), "rules" to null)
        "troth/requestBinding" -> mapOf("state" to "pending", "reason" to "Approve this folder in Troth.", "request" to "r1", "root" to "f:/stub")
        "troth/choices" -> choices(params)
        "troth/choose" -> {
            val choice = params.obj().str("choice") ?: ""
            for (p in params.obj()?.get("paths").list()) chosen[p.obj().str("uri") ?: ""] = choice
            choices(params)
        }
        "troth/openInTroth" -> mapOf("delivered" to true)
        "troth/previewStatement" -> mapOf("text" to "SELECT 1", "uri" to "", "complete" to true, "runnable" to false, "reasons" to listOf("Editors cannot run statements in this version of Troth."), "shown" to true)
        "troth/startProgram" -> mapOf("started" to true)
        "troth/configure" -> emptyMap<String, Any?>()
        else -> throw ResponseError(ResponseError.METHOD_NOT_FOUND, "stub does not offer $method")
    }
}

/** The stub's warnings: every [STUB_WRONG] is a name the database does not have. */
private fun wrongNames(text: String): List<Map<String, Any?>> = Regex(STUB_WRONG).findAll(text).map { match ->
    val range = Range(Positions.positionAt(text, match.range.first), Positions.positionAt(text, match.range.last + 1))
    mapOf("range" to range.toJson(), "severity" to 2, "source" to "Troth", "message" to "$STUB_WRONG is not a column of dbo.Orders.")
}.toList()

/**
 * The stub's colouring: every SELECT and FROM is a keyword, as the five
 * numbers a token has in LSP. The real colouring is Troth's.
 */
private fun keywordTokens(text: String): List<Int> {
    val data = ArrayList<Int>()
    var last = Position(0, 0)
    for (match in Regex("SELECT|FROM").findAll(text)) {
        val at = Positions.positionAt(text, match.range.first)
        val deltaStart = if (at.line == last.line) at.character - last.character else at.character
        data += listOf(at.line - last.line, deltaStart, match.value.length, STUB_TOKEN_TYPES.indexOf("keyword"), 0)
        last = at
    }
    return data
}

/** The stub writes out the first * of a text that names Orders, as if it had two columns. */
private fun starWrittenOut(params: Any?): List<Any?> {
    if (isOld) throw ResponseError(ResponseError.METHOD_NOT_FOUND, "this stub is old")
    if (completionDelay > 0) Thread.sleep(completionDelay)
    val uri = params.obj().child("textDocument").str("uri") ?: ""
    val text = docs[uri] ?: return emptyList()
    val star = text.indexOf('*')
    if (star < 0 || !text.contains("Orders")) return emptyList()
    val range = Range(Positions.positionAt(text, star), Positions.positionAt(text, star + 1))
    val change = mapOf("textDocument" to mapOf("uri" to uri, "version" to versions[uri]), "edits" to listOf(mapOf("range" to range.toJson(), "newText" to STUB_COLUMNS)))
    return listOf(mapOf("title" to "Write * out as column names", "kind" to "refactor.rewrite", "edit" to mapOf("documentChanges" to listOf(change))))
}

/** A folder has the database chosen for it, and Billing before that. */
private fun statusOfFolder(uri: String): Map<String, Any?> {
    if (isOld) return mapOf("state" to "unsupported", "reason" to "stub")
    val database = if (chosen[uri] == "c2") "old_archive" else "Billing"
    return status() + mapOf("target" to mapOf("profile" to "p1", "database" to "d1", "connection" to "Local SQL", "databaseName" to database, "readOnly" to true, "also" to emptyList<String>()))
}

private fun status() = mapOf(
    "state" to "bound", "reason" to "stub", "action" to "none", "root" to "f:/stub", "rootLabel" to "F:\\stub", "language" to "php",
    "target" to mapOf("profile" to "p1", "database" to "d1", "connection" to "Local SQL", "databaseName" to "Billing", "readOnly" to true, "also" to emptyList<String>()),
    "catalog" to mapOf("freshness" to "current", "notes" to emptyList<String>()),
)

/** The stub's own choices, by address; "" is none. */
private val chosen = HashMap<String, String>()

/** Two approved databases of one connection, one with an underscore in its name. */
private fun choices(params: Any?): Map<String, Any?> {
    fun name(uri: String) = if (chosen[uri] == "c2") "Local SQL / old_archive" else "Local SQL / Billing"
    return mapOf(
        "state" to "bound", "reason" to "", "action" to "none",
        "choices" to listOf(
            mapOf("id" to "c1", "connection" to "Local SQL", "database" to "Billing", "also" to listOf("Reports"), "readOnly" to false, "default" to true, "aliases" to emptyList<String>()),
            mapOf("id" to "c2", "connection" to "Local SQL", "database" to "old_archive", "also" to emptyList<String>(), "readOnly" to true, "default" to false, "aliases" to listOf("old")),
        ),
        "paths" to params.obj()?.get("paths").list().mapNotNull { it.obj() }.map { p ->
            val uri = p.str("uri") ?: ""
            val own = chosen[uri]?.takeIf { it.isNotEmpty() }
            mapOf("path" to uri.substringAfterLast('/'), "folder" to p["folder"], "own" to own, "applies" to name(uri),
                "from" to if (own != null) "its own choice" else "the default approved in Troth",
                "without" to if (own != null) "Local SQL / Billing" else null, "withoutFrom" to if (own != null) "the default approved in Troth" else null)
        },
    )
}

private fun isWord(c: Char) = c == '_' || c.isLetterOrDigit()

private fun wordAt(at: Pair<String, Position>?): String? {
    val text = docs[at?.first ?: return null] ?: return null
    val off = Positions.offsetOf(text, at.second)
    var a = off
    var z = off
    while (a > 0 && isWord(text[a - 1])) a--
    while (z < text.length && isWord(text[z])) z++
    return if (a < z) text.substring(a, z) else null
}

/** The column items, replacing the word before the cursor. */
private fun completion(at: Pair<String, Position>?): Any {
    if (completionDelay > 0) Thread.sleep(completionDelay)
    val text = docs[at?.first] ?: return mapOf("isIncomplete" to false, "items" to emptyList<Any>())
    val off = Positions.offsetOf(text, at!!.second)
    var start = off
    while (start > 0 && isWord(text[start - 1])) start--
    val range = Range(Positions.positionAt(text, start), at.second).toJson()
    fun item(label: String, newText: String, type: String) = mapOf(
        "label" to label, "kind" to 5, "detail" to "$type · Stub.dbo.Orders", "filterText" to label,
        "labelDetails" to mapOf("detail" to " $type", "description" to "Stub.dbo.Orders"),
        "textEdit" to mapOf("range" to range, "newText" to newText),
        "data" to mapOf("origin" to "Stub.dbo.Orders", "freshness" to "current", "type" to type),
    )
    // Like Troth, escape for the string's form: a $ needs a backslash where PHP interpolates.
    val dollar = if (interpolates(text, start)) "Total\\\$" else STUB_DOLLAR
    return mapOf("isIncomplete" to false, "items" to listOf(item(STUB_COLUMN, STUB_COLUMN, "int"), item(STUB_DOLLAR, dollar, "money")))
}

/** A crude reading of the PHP string the offset is in: double quotes or heredoc interpolate. */
private fun interpolates(text: String, offset: Int): Boolean {
    var i = offset - 1
    while (i >= 0) {
        when {
            text.startsWith("<<<'", i) -> return false
            text.startsWith("<<<", i) -> return true
            text[i] == '\'' -> return false
            text[i] == '"' -> return true
        }
        i--
    }
    return false
}
