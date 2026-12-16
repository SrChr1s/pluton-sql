// Package service contiene los structs que Wails expone al frontend.
package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/SrChr1s/pluton-sql/internal/config"
	"github.com/SrChr1s/pluton-sql/internal/driver"
	"github.com/SrChr1s/pluton-sql/internal/secrets"
	"github.com/SrChr1s/pluton-sql/internal/session"
)

type ConnectionService struct {
	store *config.Store
	sess  *session.Manager
	// onDelete limpia los datos asociados a una conexión (p. ej. su historial) al eliminarla.
	onDelete func(profileID string)
}

func NewConnectionService(store *config.Store, sess *session.Manager, onDelete func(profileID string)) *ConnectionService {
	return &ConnectionService{store: store, sess: sess, onDelete: onDelete}
}

// Drivers lista los motores soportados.
func (s *ConnectionService) Drivers() []string { return driver.Names() }

// DefaultPort devuelve el puerto por defecto del motor.
func (s *ConnectionService) DefaultPort(name string) int {
	d, err := driver.Get(name)
	if err != nil {
		return 0
	}
	return d.DefaultPort()
}

func (s *ConnectionService) List() ([]config.ConnectionProfile, error) { return s.store.List() }

// Save guarda el perfil. Si password no está vacía se actualiza en el llavero;
// vacía conserva la existente.
func (s *ConnectionService) Save(p config.ConnectionProfile, password string) (config.ConnectionProfile, error) {
	if err := validateProfile(p); err != nil {
		return p, err
	}
	p, err := s.store.Save(p)
	if err != nil {
		return p, err
	}
	if password != "" {
		if err := secrets.Set(p.ID, password); err != nil {
			return p, err
		}
	}
	s.sess.Close(p.ID) // fuerza reconexión con los datos nuevos
	return p, nil
}

// SaveClone guarda p como una conexión nueva (aunque traiga el ID de otra) basada en la conexión sourceID.
// Si password está vacía se copia la de la original, para no obligar a escribirla de nuevo.
func (s *ConnectionService) SaveClone(sourceID string, p config.ConnectionProfile, password string) (config.ConnectionProfile, error) {
	if password == "" && sourceID != "" {
		pw, err := secrets.Get(sourceID)
		if err != nil {
			return p, err
		}
		password = pw
	}
	p.ID = ""
	return s.Save(p, password)
}

// Disconnect cierra los pools abiertos del perfil. La siguiente operación
// vuelve a conectar.
func (s *ConnectionService) Disconnect(id string) {
	s.sess.Close(id)
}

// DisconnectDatabase cierra el pool de una sola base de datos de la conexión.
func (s *ConnectionService) DisconnectDatabase(id, database string) {
	s.sess.CloseDatabase(id, database)
}

func (s *ConnectionService) Delete(id string) error {
	s.sess.Close(id)
	if err := s.store.Delete(id); err != nil {
		return err
	}
	// La contraseña es de mejor esfuerzo: con el llavero bloqueado o ausente la conexión se borra igual (como máximo
	// queda una entrada huérfana en el llavero), en vez de quedar imposible de eliminar.
	if err := secrets.Delete(id); err != nil {
		log.Printf("conexiones: no se pudo borrar la contraseña del llavero: %v", err)
	}
	if s.onDelete != nil {
		s.onDelete(id)
	}
	return nil
}

// Test prueba una conexión sin guardarla. Si password está vacía y el perfil
// ya existe, usa la del llavero.
func (s *ConnectionService) Test(p config.ConnectionProfile, password string) error {
	if password == "" && p.ID != "" {
		pw, err := secrets.Get(p.ID)
		if err != nil {
			return err
		}
		password = pw
	}
	db, _, err := session.Open(context.Background(), p, password, "")
	if err != nil {
		return err
	}
	return db.Close()
}

// validateProfile rechaza un perfil que no podría conectar nunca.
func validateProfile(p config.ConnectionProfile) error {
	if strings.TrimSpace(p.Name) == "" {
		return errors.New("la conexión necesita un nombre")
	}
	if len([]rune(p.Name)) > 200 {
		return errors.New("el nombre de la conexión es demasiado largo (máximo 200 caracteres)")
	}
	if _, err := driver.Get(p.Driver); err != nil {
		return fmt.Errorf("motor %q no soportado", p.Driver)
	}
	if p.Port < 0 || p.Port > 65535 {
		return fmt.Errorf("el puerto %d no es válido (0 a 65535; 0 usa el del motor)", p.Port)
	}
	if p.Driver == "sqlite" && strings.TrimSpace(p.FilePath) == "" {
		return errors.New("falta el archivo de la base SQLite")
	}
	return nil
}
