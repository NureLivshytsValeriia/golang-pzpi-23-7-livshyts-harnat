package main

import (
	"database/sql"
	"errors"
	"html/template"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

// Структури даних

type DashboardData struct {
	Guests            int
	Rooms             int
	AvailableRooms    int
	OccupiedRooms     int
	Bookings          int
	Revenue           float64
	ConfirmedBookings int
	CancelledBookings int
	PopularRoomType   string
}

type Guest struct {
	ID       int
	FullName string
	Phone    string
	Email    string
}

type Room struct {
	ID            int
	Number        string
	Type          string
	PricePerNight float64
	Status        string
}

type Employee struct {
	ID       int
	FullName string
	Position string
	Phone    string
}

type Booking struct {
	ID           int
	GuestID      int
	RoomID       int
	EmployeeID   int
	GuestName    string
	RoomNumber   string
	EmployeeName string
	CheckIn      string
	CheckOut     string
	Status       string
}

type BookingPageData struct {
	Bookings  []Booking
	Guests    []Guest
	Rooms     []Room
	Employees []Employee
	Booking   Booking
}

type Payment struct {
	ID            int
	BookingID     int
	GuestName     string
	Amount        float64
	PaymentDate   string
	PaymentMethod string
	Status        string
}

// Підключення до бази даних

func connectDB() (*sql.DB, error) {
	user := os.Getenv("DB_USER")
	password := os.Getenv("DB_PASSWORD")
	host := os.Getenv("DB_HOST")
	port := os.Getenv("DB_PORT")
	dbName := os.Getenv("DB_NAME")

	dsn := user + ":" + password +
		"@tcp(" + host + ":" + port + ")/" +
		dbName + "?parseTime=true&charset=utf8mb4"

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}

	return db, nil
}

func parseID(value string) (int, error) {
	id, err := strconv.Atoi(value)
	if err != nil || id <= 0 {
		return 0, err
	}
	return id, nil
}

func renderTemplate(w http.ResponseWriter, file string, data interface{}) {
	tmpl, err := template.ParseFiles(file)
	if err != nil {
		log.Println(err)
		http.Error(w, "Помилка завантаження сторінки", http.StatusInternalServerError)
		return
	}

	if err := tmpl.Execute(w, data); err != nil {
		log.Println(err)
	}
}

// Головна сторінка
func getDashboardData(db *sql.DB) (DashboardData, error) {
	if err := updateRoomStatuses(db); err != nil {
		log.Println(err)
	}

	var data DashboardData

	queries := []struct {
		query string
		dest  *int
	}{
		{"SELECT COUNT(*) FROM guests", &data.Guests},
		{"SELECT COUNT(*) FROM rooms", &data.Rooms},
		{"SELECT COUNT(*) FROM rooms WHERE status = 'available'", &data.AvailableRooms},
		{"SELECT COUNT(*) FROM rooms WHERE status = 'occupied'", &data.OccupiedRooms},
		{"SELECT COUNT(*) FROM bookings", &data.Bookings},
	}

	for _, item := range queries {
		if err := db.QueryRow(item.query).Scan(item.dest); err != nil {
			return data, err
		}
	}

	// Загальний дохід
	err := db.QueryRow(`
		SELECT COALESCE(SUM(amount), 0)
		FROM payments
		WHERE status = 'paid'
	`).Scan(&data.Revenue)
	if err != nil {
		return data, err
	}

	// Кількість підтверджених бронювань
	err = db.QueryRow(`
		SELECT COUNT(*)
		FROM bookings
		WHERE status = 'confirmed'
	`).Scan(&data.ConfirmedBookings)
	if err != nil {
		return data, err
	}

	// Кількість скасованих бронювань
	err = db.QueryRow(`
		SELECT COUNT(*)
		FROM bookings
		WHERE status = 'cancelled'
	`).Scan(&data.CancelledBookings)
	if err != nil {
		return data, err
	}

	// Найпопулярніший тип номера
	err = db.QueryRow(`
		SELECT r.room_type
		FROM bookings b
		JOIN rooms r ON b.room_id = r.room_id
		WHERE b.status != 'cancelled'
		GROUP BY r.room_type
		ORDER BY COUNT(*) DESC
		LIMIT 1
	`).Scan(&data.PopularRoomType)

	if err == sql.ErrNoRows {
		data.PopularRoomType = "Немає даних"
	} else if err != nil {
		return data, err
	}

	return data, nil
}

// Гості

func getGuests(db *sql.DB) ([]Guest, error) {
	rows, err := db.Query(`
		SELECT guest_id, full_name, phone, email
		FROM guests
		ORDER BY guest_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var guests []Guest

	for rows.Next() {
		var g Guest

		err := rows.Scan(&g.ID, &g.FullName, &g.Phone, &g.Email)
		if err != nil {
			return nil, err
		}

		guests = append(guests, g)
	}

	return guests, rows.Err()
}

func guestsHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "Метод не дозволений", http.StatusMethodNotAllowed)
			return
		}

		guests, err := getGuests(db)
		if err != nil {
			log.Println(err)
			http.Error(w, "Помилка отримання гостей", http.StatusInternalServerError)
			return
		}

		renderTemplate(w, "templates/guests.html", guests)
	}
}

func addGuestHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Метод не дозволений", http.StatusMethodNotAllowed)
			return
		}

		name := strings.TrimSpace(r.FormValue("full_name"))
		phone := strings.TrimSpace(r.FormValue("phone"))
		email := strings.TrimSpace(r.FormValue("email"))

		if name == "" {
			http.Error(w, "Вкажіть ім'я гостя", http.StatusBadRequest)
			return
		}

		_, err := db.Exec(`
			INSERT INTO guests (full_name, phone, email)
			VALUES (?, ?, ?)
		`, name, phone, email)

		if err != nil {
			log.Println(err)
			http.Error(w, "Не вдалося додати гостя", http.StatusInternalServerError)
			return
		}

		http.Redirect(w, r, "/guests", http.StatusSeeOther)
	}
}

func editGuestHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(r.URL.Query().Get("id"))
		if err != nil {
			http.Error(w, "Некоректний ID гостя", http.StatusBadRequest)
			return
		}

		if r.Method == http.MethodGet {
			var g Guest

			err := db.QueryRow(`
				SELECT guest_id, full_name, phone, email
				FROM guests WHERE guest_id = ?
			`, id).Scan(&g.ID, &g.FullName, &g.Phone, &g.Email)

			if err == sql.ErrNoRows {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				log.Println(err)
				http.Error(w, "Помилка отримання гостя", http.StatusInternalServerError)
				return
			}

			renderTemplate(w, "templates/edit_guest.html", g)
			return
		}

		if r.Method == http.MethodPost {
			name := strings.TrimSpace(r.FormValue("full_name"))
			phone := strings.TrimSpace(r.FormValue("phone"))
			email := strings.TrimSpace(r.FormValue("email"))

			if name == "" {
				http.Error(w, "Вкажіть ім'я гостя", http.StatusBadRequest)
				return
			}

			_, err := db.Exec(`
				UPDATE guests
				SET full_name = ?, phone = ?, email = ?
				WHERE guest_id = ?
			`, name, phone, email, id)

			if err != nil {
				log.Println(err)
				http.Error(w, "Не вдалося оновити гостя", http.StatusInternalServerError)
				return
			}

			http.Redirect(w, r, "/guests", http.StatusSeeOther)
			return
		}

		http.Error(w, "Метод не дозволений", http.StatusMethodNotAllowed)
	}
}

func deleteGuestHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Метод не дозволений", http.StatusMethodNotAllowed)
			return
		}

		id, err := parseID(r.FormValue("id"))
		if err != nil {
			http.Error(w, "Некоректний ID гостя", http.StatusBadRequest)
			return
		}

		_, err = db.Exec("DELETE FROM guests WHERE guest_id = ?", id)
		if err != nil {
			log.Println(err)
			http.Error(w, "Не вдалося видалити гостя. Можливо, він має бронювання.", http.StatusBadRequest)
			return
		}

		http.Redirect(w, r, "/guests", http.StatusSeeOther)
	}
}

// Номери

func getRooms(db *sql.DB) ([]Room, error) {
	rows, err := db.Query(`
		SELECT room_id, room_number, room_type, price_per_night, status
		FROM rooms
		ORDER BY room_number
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var rooms []Room

	for rows.Next() {
		var room Room

		err := rows.Scan(
			&room.ID,
			&room.Number,
			&room.Type,
			&room.PricePerNight,
			&room.Status,
		)
		if err != nil {
			return nil, err
		}

		rooms = append(rooms, room)
	}

	return rooms, rows.Err()
}

func roomsHandler(db *sql.DB) http.HandlerFunc {
	if err := updateRoomStatuses(db); err != nil {
		log.Println(err)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		rooms, err := getRooms(db)
		if err != nil {
			log.Println(err)
			http.Error(w, "Помилка отримання номерів", http.StatusInternalServerError)
			return
		}

		renderTemplate(w, "templates/rooms.html", rooms)
	}
}

func addRoomHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Метод не підтримується", http.StatusMethodNotAllowed)
			return
		}

		number := strings.TrimSpace(r.FormValue("room_number"))
		roomType := strings.TrimSpace(r.FormValue("room_type"))
		price, err := strconv.ParseFloat(r.FormValue("price_per_night"), 64)
		status := r.FormValue("status")

		if number == "" || roomType == "" || err != nil || price <= 0 {
			http.Error(w, "Перевірте введені дані", http.StatusBadRequest)
			return
		}

		if status != "available" && status != "occupied" && status != "maintenance" {
			http.Error(w, "Некоректний статус номера", http.StatusBadRequest)
			return
		}

		_, err = db.Exec(`
			INSERT INTO rooms (room_number, room_type, price_per_night, status)
			VALUES (?, ?, ?, ?)
		`, number, roomType, price, status)

		if err != nil {
			log.Println(err)
			http.Error(w, "Не вдалося додати номер", http.StatusInternalServerError)
			return
		}

		http.Redirect(w, r, "/rooms", http.StatusSeeOther)
	}
}

func editRoomHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(r.URL.Query().Get("id"))
		if err != nil {
			http.Error(w, "Некоректний ID номера", http.StatusBadRequest)
			return
		}

		if r.Method == http.MethodGet {
			var room Room

			err := db.QueryRow(`
				SELECT room_id, room_number, room_type, price_per_night, status
				FROM rooms WHERE room_id = ?
			`, id).Scan(
				&room.ID,
				&room.Number,
				&room.Type,
				&room.PricePerNight,
				&room.Status,
			)

			if err == sql.ErrNoRows {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				log.Println(err)
				http.Error(w, "Помилка отримання номера", http.StatusInternalServerError)
				return
			}

			renderTemplate(w, "templates/edit_room.html", room)
			return
		}

		if r.Method == http.MethodPost {
			number := strings.TrimSpace(r.FormValue("room_number"))
			roomType := strings.TrimSpace(r.FormValue("room_type"))
			price, err := strconv.ParseFloat(r.FormValue("price_per_night"), 64)
			status := r.FormValue("status")

			if number == "" || roomType == "" || err != nil || price <= 0 {
				http.Error(w, "Перевірте введені дані", http.StatusBadRequest)
				return
			}

			if status != "available" && status != "occupied" && status != "maintenance" {
				http.Error(w, "Некоректний статус номера", http.StatusBadRequest)
				return
			}

			_, err = db.Exec(`
				UPDATE rooms
				SET room_number = ?, room_type = ?, price_per_night = ?, status = ?
				WHERE room_id = ?
			`, number, roomType, price, status, id)

			if err != nil {
				log.Println(err)
				http.Error(w, "Не вдалося оновити номер", http.StatusInternalServerError)
				return
			}

			http.Redirect(w, r, "/rooms", http.StatusSeeOther)
			return
		}

		http.Error(w, "Метод не підтримується", http.StatusMethodNotAllowed)
	}
}

func deleteRoomHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Метод не підтримується", http.StatusMethodNotAllowed)
			return
		}

		id, err := parseID(r.FormValue("id"))
		if err != nil {
			http.Error(w, "Некоректний ID номера", http.StatusBadRequest)
			return
		}

		_, err = db.Exec("DELETE FROM rooms WHERE room_id = ?", id)
		if err != nil {
			log.Println(err)
			http.Error(w, "Не вдалося видалити номер. Можливо, він має бронювання.", http.StatusBadRequest)
			return
		}

		http.Redirect(w, r, "/rooms", http.StatusSeeOther)
	}
}

// Співробітники

func getEmployees(db *sql.DB) ([]Employee, error) {
	rows, err := db.Query(`
		SELECT employee_id, full_name, position, phone
		FROM employees
		ORDER BY employee_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var employees []Employee

	for rows.Next() {
		var e Employee

		err := rows.Scan(&e.ID, &e.FullName, &e.Position, &e.Phone)
		if err != nil {
			return nil, err
		}

		employees = append(employees, e)
	}

	return employees, rows.Err()
}

func employeesHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		employees, err := getEmployees(db)
		if err != nil {
			log.Println(err)
			http.Error(w, "Помилка отримання співробітників", http.StatusInternalServerError)
			return
		}

		renderTemplate(w, "templates/employees.html", employees)
	}
}

func addEmployeeHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Метод не підтримується", http.StatusMethodNotAllowed)
			return
		}

		name := strings.TrimSpace(r.FormValue("full_name"))
		position := strings.TrimSpace(r.FormValue("position"))
		phone := strings.TrimSpace(r.FormValue("phone"))

		if name == "" || position == "" {
			http.Error(w, "Заповніть обов'язкові поля", http.StatusBadRequest)
			return
		}

		_, err := db.Exec(`
			INSERT INTO employees (full_name, position, phone)
			VALUES (?, ?, ?)
		`, name, position, phone)

		if err != nil {
			log.Println(err)
			http.Error(w, "Не вдалося додати співробітника", http.StatusInternalServerError)
			return
		}

		http.Redirect(w, r, "/employees", http.StatusSeeOther)
	}
}

func editEmployeeHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(r.URL.Query().Get("id"))
		if err != nil {
			http.Error(w, "Некоректний ID", http.StatusBadRequest)
			return
		}

		if r.Method == http.MethodGet {
			var e Employee

			err := db.QueryRow(`
				SELECT employee_id, full_name, position, phone
				FROM employees WHERE employee_id = ?
			`, id).Scan(&e.ID, &e.FullName, &e.Position, &e.Phone)

			if err == sql.ErrNoRows {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				log.Println(err)
				http.Error(w, "Помилка отримання співробітника", http.StatusInternalServerError)
				return
			}

			renderTemplate(w, "templates/edit_employee.html", e)
			return
		}

		if r.Method == http.MethodPost {
			name := strings.TrimSpace(r.FormValue("full_name"))
			position := strings.TrimSpace(r.FormValue("position"))
			phone := strings.TrimSpace(r.FormValue("phone"))

			if name == "" || position == "" {
				http.Error(w, "Заповніть обов'язкові поля", http.StatusBadRequest)
				return
			}

			_, err := db.Exec(`
				UPDATE employees
				SET full_name = ?, position = ?, phone = ?
				WHERE employee_id = ?
			`, name, position, phone, id)

			if err != nil {
				log.Println(err)
				http.Error(w, "Не вдалося оновити співробітника", http.StatusInternalServerError)
				return
			}

			http.Redirect(w, r, "/employees", http.StatusSeeOther)
			return
		}

		http.Error(w, "Метод не підтримується", http.StatusMethodNotAllowed)
	}
}

func deleteEmployeeHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Метод не підтримується", http.StatusMethodNotAllowed)
			return
		}

		id, err := parseID(r.FormValue("id"))
		if err != nil {
			http.Error(w, "Некоректний ID", http.StatusBadRequest)
			return
		}

		// При видаленні співробітника його бронювання залишаються,
		// але поле employee_id стає порожнім.
		_, err = db.Exec(`
			UPDATE bookings SET employee_id = NULL
			WHERE employee_id = ?
		`, id)
		if err != nil {
			log.Println(err)
			http.Error(w, "Не вдалося оновити бронювання", http.StatusBadRequest)
			return
		}

		_, err = db.Exec("DELETE FROM employees WHERE employee_id = ?", id)
		if err != nil {
			log.Println(err)
			http.Error(w, "Не вдалося видалити співробітника", http.StatusBadRequest)
			return
		}

		http.Redirect(w, r, "/employees", http.StatusSeeOther)
	}
}

// Платежі

type PaymentPageData struct {
	Payments []Payment
	Bookings []Booking
	Payment  Payment
}

func getPayments(db *sql.DB) ([]Payment, error) {
	rows, err := db.Query(`
		SELECT p.payment_id, p.booking_id, g.full_name,
		       p.amount,
		       DATE_FORMAT(p.payment_date, '%Y-%m-%d'),
		       p.payment_method, p.status
		FROM payments p
		JOIN bookings b ON p.booking_id = b.booking_id
		JOIN guests g ON b.guest_id = g.guest_id
		ORDER BY p.payment_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var payments []Payment

	for rows.Next() {
		var p Payment

		err := rows.Scan(
			&p.ID,
			&p.BookingID,
			&p.GuestName,
			&p.Amount,
			&p.PaymentDate,
			&p.PaymentMethod,
			&p.Status,
		)
		if err != nil {
			return nil, err
		}

		payments = append(payments, p)
	}

	return payments, rows.Err()
}

func getPaymentPageData(db *sql.DB) (PaymentPageData, error) {
	var data PaymentPageData
	var err error

	data.Payments, err = getPayments(db)
	if err != nil {
		return data, err
	}

	data.Bookings, err = getBookings(db)

	return data, err
}

func paymentsHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "Метод не підтримується", http.StatusMethodNotAllowed)
			return
		}

		data, err := getPaymentPageData(db)
		if err != nil {
			log.Println(err)
			http.Error(w, "Помилка отримання платежів", http.StatusInternalServerError)
			return
		}

		renderTemplate(w, "templates/payments.html", data)
	}
}

func addPaymentHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Метод не підтримується", http.StatusMethodNotAllowed)
			return
		}

		bookingID, err := strconv.Atoi(r.FormValue("booking_id"))
		amount, amountErr := strconv.ParseFloat(r.FormValue("amount"), 64)
		paymentDate := r.FormValue("payment_date")
		paymentMethod := strings.TrimSpace(r.FormValue("payment_method"))
		status := r.FormValue("status")

		if err != nil || bookingID <= 0 ||
			amountErr != nil || amount <= 0 ||
			paymentMethod == "" {
			http.Error(w, "Перевірте введені дані", http.StatusBadRequest)
			return
		}

		if _, err := time.Parse("2006-01-02", paymentDate); err != nil {
			http.Error(w, "Некоректна дата платежу", http.StatusBadRequest)
			return
		}

		if status != "paid" && status != "pending" && status != "refunded" {
			http.Error(w, "Некоректний статус платежу", http.StatusBadRequest)
			return
		}

		_, err = db.Exec(`
			INSERT INTO payments
			(booking_id, amount, payment_date, payment_method, status)
			VALUES (?, ?, ?, ?, ?)
		`, bookingID, amount, paymentDate, paymentMethod, status)

		if err != nil {
			log.Println(err)
			http.Error(w, "Не вдалося додати платіж", http.StatusBadRequest)
			return
		}

		http.Redirect(w, r, "/payments", http.StatusSeeOther)
	}
}
func editPaymentHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(r.URL.Query().Get("id"))
		if err != nil {
			http.Error(w, "Некоректний ID платежу", http.StatusBadRequest)
			return
		}

		if r.Method == http.MethodGet {
			data, err := getPaymentPageData(db)
			if err != nil {
				log.Println(err)
				http.Error(w, "Помилка отримання даних", http.StatusInternalServerError)
				return
			}

			err = db.QueryRow(`
				SELECT payment_id, booking_id, amount,
				       DATE_FORMAT(payment_date, '%Y-%m-%d'),
				       payment_method, status
				FROM payments
				WHERE payment_id = ?
			`, id).Scan(
				&data.Payment.ID,
				&data.Payment.BookingID,
				&data.Payment.Amount,
				&data.Payment.PaymentDate,
				&data.Payment.PaymentMethod,
				&data.Payment.Status,
			)

			if err == sql.ErrNoRows {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				log.Println(err)
				http.Error(w, "Помилка отримання платежу", http.StatusInternalServerError)
				return
			}

			renderTemplate(w, "templates/edit_payment.html", data)
			return
		}

		if r.Method == http.MethodPost {
			bookingID, err := strconv.Atoi(r.FormValue("booking_id"))
			amount, amountErr := strconv.ParseFloat(r.FormValue("amount"), 64)
			paymentDate := r.FormValue("payment_date")
			paymentMethod := strings.TrimSpace(r.FormValue("payment_method"))
			status := r.FormValue("status")

			if err != nil || bookingID <= 0 ||
				amountErr != nil || amount <= 0 ||
				paymentMethod == "" {
				http.Error(w, "Перевірте введені дані", http.StatusBadRequest)
				return
			}

			if _, err := time.Parse("2006-01-02", paymentDate); err != nil {
				http.Error(w, "Некоректна дата платежу", http.StatusBadRequest)
				return
			}

			if status != "paid" && status != "pending" && status != "refunded" {
				http.Error(w, "Некоректний статус платежу", http.StatusBadRequest)
				return
			}

			_, err = db.Exec(`
				UPDATE payments
				SET booking_id = ?, amount = ?, payment_date = ?,
				    payment_method = ?, status = ?
				WHERE payment_id = ?
			`, bookingID, amount, paymentDate, paymentMethod, status, id)

			if err != nil {
				log.Println(err)
				http.Error(w, "Не вдалося оновити платіж", http.StatusBadRequest)
				return
			}

			http.Redirect(w, r, "/payments", http.StatusSeeOther)
			return
		}

		http.Error(w, "Метод не підтримується", http.StatusMethodNotAllowed)
	}
}

func deletePaymentHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Метод не підтримується", http.StatusMethodNotAllowed)
			return
		}

		id, err := parseID(r.FormValue("id"))
		if err != nil {
			http.Error(w, "Некоректний ID платежу", http.StatusBadRequest)
			return
		}

		_, err = db.Exec(
			"DELETE FROM payments WHERE payment_id = ?",
			id,
		)

		if err != nil {
			log.Println(err)
			http.Error(w, "Не вдалося видалити платіж", http.StatusBadRequest)
			return
		}

		http.Redirect(w, r, "/payments", http.StatusSeeOther)
	}
}

// Бронювання

func getBookings(db *sql.DB) ([]Booking, error) {
	rows, err := db.Query(`
		SELECT b.booking_id, b.guest_id, b.room_id,
			   COALESCE(b.employee_id, 0),
			   g.full_name, r.room_number,
			   COALESCE(e.full_name, ''),
			   DATE_FORMAT(b.check_in_date, '%Y-%m-%d'),
			   DATE_FORMAT(b.check_out_date, '%Y-%m-%d'),
			   b.status
		FROM bookings b
		JOIN guests g ON b.guest_id = g.guest_id
		JOIN rooms r ON b.room_id = r.room_id
		LEFT JOIN employees e ON b.employee_id = e.employee_id
		ORDER BY b.booking_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var bookings []Booking

	for rows.Next() {
		var b Booking

		err := rows.Scan(
			&b.ID,
			&b.GuestID,
			&b.RoomID,
			&b.EmployeeID,
			&b.GuestName,
			&b.RoomNumber,
			&b.EmployeeName,
			&b.CheckIn,
			&b.CheckOut,
			&b.Status,
		)
		if err != nil {
			return nil, err
		}

		bookings = append(bookings, b)
	}

	return bookings, rows.Err()
}

func getBookingPageData(db *sql.DB) (BookingPageData, error) {
	var data BookingPageData
	var err error

	data.Bookings, err = getBookings(db)
	if err != nil {
		return data, err
	}

	data.Guests, err = getGuests(db)
	if err != nil {
		return data, err
	}

	data.Rooms, err = getRooms(db)
	if err != nil {
		return data, err
	}

	data.Employees, err = getEmployees(db)

	return data, err
}

func bookingsHandler(db *sql.DB) http.HandlerFunc {
	if err := updateRoomStatuses(db); err != nil {
		log.Println(err)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := getBookingPageData(db)
		if err != nil {
			log.Println(err)
			http.Error(w, "Помилка отримання бронювань", http.StatusInternalServerError)
			return
		}

		renderTemplate(w, "templates/bookings.html", data)
	}
}

// Проста перевірка номера та дат

func checkBookingData(db *sql.DB, roomID int, checkIn, checkOut string, bookingID int) error {
	inDate, err := time.Parse("2006-01-02", checkIn)
	if err != nil {
		return errors.New("Некоректна дата заїзду")
	}

	outDate, err := time.Parse("2006-01-02", checkOut)
	if err != nil || !outDate.After(inDate) {
		return errors.New("Дата виїзду повинна бути пізніше дати заїзду")
	}

	var roomStatus string

	err = db.QueryRow(
		"SELECT status FROM rooms WHERE room_id = ?",
		roomID,
	).Scan(&roomStatus)

	if err == sql.ErrNoRows {
		return errors.New("Номер не знайдено")
	}

	if err != nil {
		return err
	}

	if roomStatus == "maintenance" {
		return errors.New("Номер перебуває на обслуговуванні")
	}

	var count int

	query := `
        SELECT COUNT(*)
        FROM bookings
        WHERE room_id = ?
          AND status IN ('pending', 'confirmed')
          AND check_in_date < ?
          AND check_out_date > ?
    `

	args := []interface{}{roomID, checkOut, checkIn}

	if bookingID > 0 {
		query += " AND booking_id != ?"
		args = append(args, bookingID)
	}

	err = db.QueryRow(query, args...).Scan(&count)
	if err != nil {
		return err
	}

	if count > 0 {
		return errors.New("Номер вже заброньований на вибрані дати")
	}

	return nil
}

func updateRoomStatuses(db *sql.DB) error {
	_, err := db.Exec(`
        UPDATE rooms r
        SET r.status = CASE
            WHEN EXISTS (
                SELECT 1
                FROM bookings b
                WHERE b.room_id = r.room_id
                  AND b.status = 'confirmed'
                  AND CURRENT_DATE >= b.check_in_date
                  AND CURRENT_DATE < b.check_out_date
            )
            THEN 'occupied'
            ELSE 'available'
        END
        WHERE r.status IN ('available', 'occupied')
    `)

	return err
}

func addBookingHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Метод не підтримується", http.StatusMethodNotAllowed)
			return
		}

		guestID, err1 := strconv.Atoi(r.FormValue("guest_id"))
		roomID, err2 := strconv.Atoi(r.FormValue("room_id"))
		employeeValue := r.FormValue("employee_id")
		checkIn := r.FormValue("check_in_date")
		checkOut := r.FormValue("check_out_date")
		status := r.FormValue("status")

		if err1 != nil || err2 != nil || guestID <= 0 || roomID <= 0 {
			http.Error(w, "Перевірте вибір гостя та номера", http.StatusBadRequest)
			return
		}

		if err := checkBookingData(db, roomID, checkIn, checkOut, 0); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		if status != "pending" && status != "confirmed" &&
			status != "cancelled" && status != "completed" {
			http.Error(w, "Некоректний статус бронювання", http.StatusBadRequest)
			return
		}

		var employeeID interface{}

		if employeeValue != "" {
			id, err := strconv.Atoi(employeeValue)
			if err != nil || id <= 0 {
				http.Error(w, "Некоректний співробітник", http.StatusBadRequest)
				return
			}
			employeeID = id
		}

		_, err := db.Exec(`
			INSERT INTO bookings
			(guest_id, room_id, employee_id, check_in_date, check_out_date, status)
			VALUES (?, ?, ?, ?, ?, ?)
		`, guestID, roomID, employeeID, checkIn, checkOut, status)

		if err := updateRoomStatuses(db); err != nil {
			log.Println(err)
		}
		if err != nil {
			log.Println(err)
			http.Error(w, "Не вдалося додати бронювання", http.StatusBadRequest)
			return
		}

		http.Redirect(w, r, "/bookings", http.StatusSeeOther)
	}
}

func editBookingHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(r.URL.Query().Get("id"))
		if err != nil {
			http.Error(w, "Некоректний ID бронювання", http.StatusBadRequest)
			return
		}

		if r.Method == http.MethodGet {
			data, err := getBookingPageData(db)
			if err != nil {
				log.Println(err)
				http.Error(w, "Помилка отримання даних", http.StatusInternalServerError)
				return
			}

			err = db.QueryRow(`
				SELECT booking_id, guest_id, room_id,
					   COALESCE(employee_id, 0),
					   DATE_FORMAT(check_in_date, '%Y-%m-%d'),
					   DATE_FORMAT(check_out_date, '%Y-%m-%d'),
					   status
				FROM bookings
				WHERE booking_id = ?
			`, id).Scan(
				&data.Booking.ID,
				&data.Booking.GuestID,
				&data.Booking.RoomID,
				&data.Booking.EmployeeID,
				&data.Booking.CheckIn,
				&data.Booking.CheckOut,
				&data.Booking.Status,
			)

			if err == sql.ErrNoRows {
				http.NotFound(w, r)
				return
			}
			if err != nil {
				log.Println(err)
				http.Error(w, "Помилка отримання бронювання", http.StatusInternalServerError)
				return
			}

			renderTemplate(w, "templates/edit_booking.html", data)
			return
		}

		if r.Method == http.MethodPost {
			guestID, err1 := strconv.Atoi(r.FormValue("guest_id"))
			roomID, err2 := strconv.Atoi(r.FormValue("room_id"))
			employeeValue := r.FormValue("employee_id")
			checkIn := r.FormValue("check_in_date")
			checkOut := r.FormValue("check_out_date")
			status := r.FormValue("status")

			if err1 != nil || err2 != nil || guestID <= 0 || roomID <= 0 {
				http.Error(w, "Перевірте вибір гостя та номера", http.StatusBadRequest)
				return
			}

			if err := checkBookingData(db, roomID, checkIn, checkOut, id); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}

			if status != "pending" && status != "confirmed" &&
				status != "cancelled" && status != "completed" {
				http.Error(w, "Некоректний статус бронювання", http.StatusBadRequest)
				return
			}

			var employeeID interface{}

			if employeeValue != "" {
				employee, err := strconv.Atoi(employeeValue)
				if err != nil || employee <= 0 {
					http.Error(w, "Некоректний співробітник", http.StatusBadRequest)
					return
				}
				employeeID = employee
			}

			_, err := db.Exec(`
				UPDATE bookings
				SET guest_id = ?, room_id = ?, employee_id = ?,
					check_in_date = ?, check_out_date = ?, status = ?
				WHERE booking_id = ?
			`, guestID, roomID, employeeID, checkIn, checkOut, status, id)

			if err := updateRoomStatuses(db); err != nil {
				log.Println(err)
			}
			if err != nil {
				log.Println(err)
				http.Error(w, "Не вдалося оновити бронювання", http.StatusBadRequest)
				return
			}

			http.Redirect(w, r, "/bookings", http.StatusSeeOther)
			return
		}

		http.Error(w, "Метод не підтримується", http.StatusMethodNotAllowed)
	}
}

func deleteBookingHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Метод не підтримується", http.StatusMethodNotAllowed)
			return
		}

		id, err := parseID(r.FormValue("id"))
		if err != nil {
			http.Error(w, "Некоректний ID бронювання", http.StatusBadRequest)
			return
		}

		// Спочатку видаляємо пов'язані записи.
		_, err = db.Exec("DELETE FROM stays WHERE booking_id = ?", id)
		if err != nil {
			log.Println(err)
			http.Error(w, "Не вдалося видалити дані про проживання", http.StatusBadRequest)
			return
		}

		_, err = db.Exec("DELETE FROM payments WHERE booking_id = ?", id)
		if err != nil {
			log.Println(err)
			http.Error(w, "Не вдалося видалити платежі", http.StatusBadRequest)
			return
		}

		_, err = db.Exec("DELETE FROM bookings WHERE booking_id = ?", id)
		if err != nil {
			log.Println(err)
			http.Error(w, "Не вдалося видалити бронювання", http.StatusBadRequest)
			return
		}
		if err := updateRoomStatuses(db); err != nil {
			log.Println(err)
		}
		http.Redirect(w, r, "/bookings", http.StatusSeeOther)
	}
}

// Запуск програми

func main() {
	db, err := connectDB()
	if err != nil {
		log.Fatal("Помилка підключення до MySQL: ", err)
	}
	defer db.Close()

	indexTmpl := template.Must(template.ParseFiles("templates/index.html"))

	mux := http.NewServeMux()

	mux.Handle("/static/", http.StripPrefix(
		"/static/",
		http.FileServer(http.Dir("static")),
	))

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}

		data, err := getDashboardData(db)
		if err != nil {
			log.Println(err)
			http.Error(w, "Помилка отримання даних", http.StatusInternalServerError)
			return
		}

		if err := indexTmpl.Execute(w, data); err != nil {
			log.Println(err)
		}
	})

	// Гості
	mux.HandleFunc("/guests", guestsHandler(db))
	mux.HandleFunc("/guests/add", addGuestHandler(db))
	mux.HandleFunc("/guests/edit", editGuestHandler(db))
	mux.HandleFunc("/guests/delete", deleteGuestHandler(db))

	// Номери
	mux.HandleFunc("/rooms", roomsHandler(db))
	mux.HandleFunc("/rooms/add", addRoomHandler(db))
	mux.HandleFunc("/rooms/edit", editRoomHandler(db))
	mux.HandleFunc("/rooms/delete", deleteRoomHandler(db))

	// Співробітники
	mux.HandleFunc("/employees", employeesHandler(db))
	mux.HandleFunc("/employees/add", addEmployeeHandler(db))
	mux.HandleFunc("/employees/edit", editEmployeeHandler(db))
	mux.HandleFunc("/employees/delete", deleteEmployeeHandler(db))

	// Бронювання
	mux.HandleFunc("/bookings", bookingsHandler(db))
	mux.HandleFunc("/bookings/add", addBookingHandler(db))
	mux.HandleFunc("/bookings/edit", editBookingHandler(db))
	mux.HandleFunc("/bookings/delete", deleteBookingHandler(db))

	// Платежі
	mux.HandleFunc("/payments", paymentsHandler(db))
	mux.HandleFunc("/payments/add", addPaymentHandler(db))
	mux.HandleFunc("/payments/edit", editPaymentHandler(db))
	mux.HandleFunc("/payments/delete", deletePaymentHandler(db))

	log.Println("Успішне підключення до hotel_db")
	log.Println("Сервер запущено: http://localhost:8080")

	log.Fatal(http.ListenAndServe(":8080", mux))
}
