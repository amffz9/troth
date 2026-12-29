package troth.jetbrains

import com.intellij.openapi.application.ApplicationManager
import com.intellij.openapi.components.PersistentStateComponent
import com.intellij.openapi.components.RoamingType
import com.intellij.openapi.components.Service
import com.intellij.openapi.components.State
import com.intellij.openapi.components.Storage
import troth.jetbrains.protocol.TrothOptions

/**
 * Troth's own application-level settings, in troth.xml of the IDE's options
 * folder. Nothing here is read from or written to a project, and no other
 * IDE setting is touched.
 */
@Service(Service.Level.APP)
@State(name = "TrothSettings", storages = [Storage(value = "troth.xml", roamingType = RoamingType.DISABLED)])
class TrothSettings : PersistentStateComponent<TrothSettings.State> {
    class State {
        /** The `troth` program; empty means the default install locations, then PATH. */
        var executablePath: String = ""

        /** Use `troth editor --demo`, the link of `troth --demo`. */
        var demo: Boolean = false

        /** Automatic suggestions from Troth inside the strings of a program; the name is from when that was PHP only. */
        var autoPhp: Boolean = true

        /** Automatic suggestions from Troth in SQL files also where the IDE has SQL support of its own; without that support they are always Troth's. */
        var autoSql: Boolean = false

        /**
         * Who colours SQL: [COLOUR_AUTO] is Troth where the IDE has no SQL
         * support of its own, [COLOUR_ALWAYS] Troth everywhere, [COLOUR_NEVER] not Troth.
         */
        var colour: String = COLOUR_AUTO

        /** Query builder methods that take SQL, one per line as `method:argument:kind`. */
        var builders: String = ""
        var fullNames: Boolean = false
        var spaceTrigger: Boolean = false

        /** How to read SQL without a database, by the address of the file or folder; kept here, outside the project. */
        var dialects: MutableMap<String, String> = mutableMapOf()
    }

    private var state = State()

    override fun getState(): State = state

    override fun loadState(s: State) {
        state = s
    }

    val executablePath: String get() = state.executablePath
    val demo: Boolean get() = state.demo
    val autoPhp: Boolean get() = state.autoPhp
    val autoSql: Boolean get() = state.autoSql
    val colour: String get() = state.colour
    val dialects: Map<String, String> get() = state.dialects

    fun options(): TrothOptions = TrothOptions(TrothOptions.parseBuilders(state.builders), state.spaceTrigger, state.fullNames, state.dialects.toMap())

    fun update(change: State.() -> Unit) {
        val before = copy(state)
        state.change()
        val after = copy(state)
        ApplicationManager.getApplication().messageBus.syncPublisher(TrothSettingsListener.TOPIC).changed(before, after)
    }

    companion object {
        const val COLOUR_AUTO = "auto"
        const val COLOUR_ALWAYS = "always"
        const val COLOUR_NEVER = "never"

        fun get(): TrothSettings = ApplicationManager.getApplication().getService(TrothSettings::class.java)

        fun copy(s: State) = State().also {
            it.executablePath = s.executablePath
            it.demo = s.demo
            it.autoPhp = s.autoPhp
            it.autoSql = s.autoSql
            it.colour = s.colour
            it.builders = s.builders
            it.fullNames = s.fullNames
            it.spaceTrigger = s.spaceTrigger
            it.dialects = s.dialects.toMutableMap()
        }
    }
}

fun interface TrothSettingsListener {
    fun changed(before: TrothSettings.State, after: TrothSettings.State)

    companion object {
        val TOPIC = com.intellij.util.messages.Topic.create("Troth settings", TrothSettingsListener::class.java)
    }
}
