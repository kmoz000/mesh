import { render } from "solid-js/web";
import { Router, Route } from "@solidjs/router";
import { MetaProvider } from "@solidjs/meta";
import { Layout } from "./components/Layout";
import HomePage from "./routes/index";
import DocPage from "./routes/docs/[slug]";
import InstallPage from "./routes/install";
import "./styles/global.css";

function App() {
  return (
    <MetaProvider>
      <Router root={Layout}>
        <Route path="/" component={HomePage} />
        <Route path="/docs/papers/:slug" component={DocPage} />
        <Route path="/docs/:slug" component={DocPage} />
        <Route path="/install" component={InstallPage} />
      </Router>
    </MetaProvider>
  );
}

const root = document.getElementById("app");
if (!root) throw new Error("Root element #app not found");
render(() => <App />, root);
