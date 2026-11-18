import { Router, Route } from '@solidjs/router';
import { Layout } from './components/Layout';
import { DocPage } from './components/DocPage';
import { HomePage } from './components/HomePage';
import { InstallPage } from './components/InstallPage';
import { useMotionRouter } from './engine/solid';

function Root(props: { children: any }) {
  useMotionRouter();
  return <Layout>{props.children}</Layout>;
}

export default function App() {
  return (
    <Router root={Root}>
      <Route path="/" component={HomePage} />
      <Route path="/docs/papers/:slug" component={DocPage} />
      <Route path="/docs/:slug" component={DocPage} />
      <Route path="/install" component={InstallPage} />
    </Router>
  );
}
