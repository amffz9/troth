package hostsql

import (
	"path"
	"strings"
)

// Language is a programming language whose strings may hold SQL. It says how
// the source is cut into tokens and how strings are put together; all else
// (chains, holes, offset maps, edits) is the same for every language.
type Language struct {
	ID   string // as editors name it: the LSP languageId
	Name string // for people

	otherIDs   []string
	extensions []string

	scan     func(l *lexer) // cuts the whole source into tokens
	concat   string         // the operator that joins two strings
	appendTo string         // the operator that adds to a variable
	member   []string       // what stands between a value and its member
	variable tokKind        // how a variable's name is lexed

	lineEnds        bool // the end of a line can end a statement
	adjacentStrings bool // strings side by side are one string
	stringMethods   bool // a string literal can have methods: "...".trimIndent()
	uncertainCalls  bool // look for calls that take part of a text (partOfMore)
}

// PHP finds SQL in single- and double-quoted strings, heredocs and nowdocs.
var PHP = &Language{ID: "php", Name: "PHP", extensions: []string{".php", ".phtml", ".inc"},
	concat: ".", appendTo: ".=", member: []string{"->", "?->", "::"}, variable: tkVar}

var (
	Java   = codeLanguage("java", "Java", ".java")
	Kotlin = codeLanguage("kotlin", "Kotlin", ".kt", ".kts")
	CSharp = codeLanguage("csharp", "C#", ".cs", ".csx")
	// JavaScript also reads TypeScript, whose strings are the same.
	JavaScript = codeLanguage("javascript", "JavaScript", ".js", ".mjs", ".cjs", ".jsx")
	TypeScript = codeLanguage("typescript", "TypeScript", ".ts", ".mts", ".cts", ".tsx")
	Python     = codeLanguage("python", "Python", ".py", ".pyi")
	Go         = codeLanguage("go", "Go", ".go")
)

// Languages are all languages whose strings are read.
var Languages = []*Language{PHP, Java, Kotlin, CSharp, JavaScript, TypeScript, Python, Go}

// codeLanguage is what the languages other than PHP have in common.
func codeLanguage(id, name string, extensions ...string) *Language {
	return &Language{ID: id, Name: name, extensions: extensions,
		concat: "+", appendTo: "+=", member: []string{".", "?.", "::"}, variable: tkIdent,
		stringMethods: true, uncertainCalls: true}
}

func init() { // here because the scanners refer back to their language
	PHP.scan = scanPHP
	JavaScript.otherIDs = []string{"javascriptreact"}
	TypeScript.otherIDs = []string{"typescriptreact"}
	for _, l := range []*Language{Kotlin, JavaScript, TypeScript, Python, Go} {
		l.lineEnds = true
	}
	Python.adjacentStrings = true
	Java.scan = javaSyntax.scan
	Kotlin.scan = kotlinSyntax.scan
	CSharp.scan = csharpSyntax.scan
	JavaScript.scan = scriptSyntax.scan
	TypeScript.scan = scriptSyntax.scan
	Python.scan = pythonSyntax.scan
	Go.scan = goSyntax.scan
}

// LanguageOf finds the language of a document by the editor's name for it,
// else by its file extension; nil when Troth does not read it.
func LanguageOf(id, uri string) *Language {
	id = strings.ToLower(id)
	for _, l := range Languages {
		if l.ID == id {
			return l
		}
		for _, other := range l.otherIDs {
			if other == id {
				return l
			}
		}
	}
	ext := strings.ToLower(path.Ext(uri))
	for _, l := range Languages {
		for _, e := range l.extensions {
			if e == ext {
				return l
			}
		}
	}
	return nil
}
