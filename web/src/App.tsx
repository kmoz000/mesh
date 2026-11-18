import { Router, Route } from '@solidjs/router';
import { Layout } from './components/Layout';
import { DocPage } from './components/DocPage';
import { HomePage } from './components/HomePage';
import { InstallPage } from './components/InstallPage';

export default function App() {
  return (
    <Router root={Layout}>
      <Route path="/" component={HomePage} />
      <Route path="/docs/papers/:slug" component={DocPage} />
      <Route path="/docs/:slug" component={DocPage} />
      <Route path="/install" component={InstallPage} />
    </Router>
  );
}
