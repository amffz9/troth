package shell

// services gives the recorder to the bridge as every service it also
// records, so that the dispatch test reaches them as the window would.
// Each service's recorder methods are in a file of their own.
func (r *recorder) services() Services {
	return Services{MCP: r, Editors: r, Updates: r, Background: r, SignIn: recordedSignIn{r}}
}
