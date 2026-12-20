import { BrowserRouter, Link, Route, Routes } from 'react-router-dom'
import { FlightsPage } from './pages/FlightsPage'
import { OrderPage } from './pages/OrderPage'

function App() {
  return (
    <BrowserRouter>
      <header className="topbar">
        <Link to="/" className="brand">
          ✈ Flight Booking
        </Link>
      </header>
      <main className="container">
        <Routes>
          <Route path="/" element={<FlightsPage />} />
          <Route path="/orders/:orderId" element={<OrderPage />} />
          <Route
            path="*"
            element={
              <p>
                Page not found. <Link to="/">Back to flights</Link>
              </p>
            }
          />
        </Routes>
      </main>
    </BrowserRouter>
  )
}

export default App
