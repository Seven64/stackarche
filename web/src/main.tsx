// Startpunkt der Weboberfläche: React, Gestaltung und das Programm laden.
import { createRoot } from 'react-dom/client'
import './styles.css'
import App from './App'

// Die Oberfläche in das leere Element mit der Kennung „root“ aus index.html zeichnen.
createRoot(document.getElementById('root')!).render(<App />)
