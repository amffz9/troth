package troth.jetbrains

import com.intellij.openapi.options.BoundConfigurable
import com.intellij.openapi.ui.DialogPanel
import com.intellij.ui.dsl.builder.AlignX
import com.intellij.ui.dsl.builder.bindSelected
import com.intellij.ui.dsl.builder.bindText
import com.intellij.ui.dsl.builder.panel
import com.intellij.ui.dsl.builder.rows

/** Settings | Tools | Troth. Application level only. */
class TrothConfigurable : BoundConfigurable("Troth") {
    private val edited = TrothSettings.copy(TrothSettings.get().state)

    override fun createPanel(): DialogPanel = panel {
        group("Program") {
            row("Troth program:") {
                textField().bindText(edited::executablePath).align(AlignX.FILL)
                    .comment("Leave empty for the default install location, then PATH. Never taken from a project.")
            }
            row {
                checkBox("Use the demo data of troth --demo").bindSelected(edited::demo)
            }
        }
        group("Automatic suggestions") {
            row {
                checkBox("In PHP strings").bindSelected(edited::autoPhp)
            }
            row {
                checkBox("In SQL files").bindSelected(edited::autoSql)
                    .comment("Off by default, so the IDE's own SQL support supplies them. Troth: Complete Here always asks Troth.")
            }
            row {
                checkBox("Also suggest after a space").bindSelected(edited::spaceTrigger)
                    .comment("Takes effect when the connection restarts.")
            }
        }
        group("PHP query builders") {
            row {
                textArea().bindText(edited::builders).rows(4).align(AlignX.FILL)
                    .comment("Methods that take SQL, one per line as method:argument:kind, for example where:0:condition. Kinds: table, columns, condition, raw. No method is assumed to take SQL unless listed.")
            }
            row {
                checkBox("Write tables as Database.schema.Table").bindSelected(edited::fullNames)
            }
        }
    }

    override fun apply() {
        super.apply()
        TrothSettings.get().update {
            executablePath = edited.executablePath.trim()
            demo = edited.demo
            autoPhp = edited.autoPhp
            autoSql = edited.autoSql
            spaceTrigger = edited.spaceTrigger
            builders = edited.builders
            fullNames = edited.fullNames
        }
    }
}
