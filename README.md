<img src="docs/capturas/portada.png" width="100%" alt="Reloj. Un módulo para SALE, mesas por tiempo. Cada mesa cobra su tiempo. Al lado, las pantallas de cliente y de equipo con las mesas corriendo.">

# Reloj

[SALE](https://github.com/sale-mx/sale-modulo) cobra con CoDi en México: tu cliente acepta el cobro en la app de su banco, sin tarjeta ni terminal.
**Reloj** es el reloj de tus mesas dentro de SALE: para billar, renta por hora, ludotecas, cibercafés y cualquier negocio que cobra por el tiempo que se usa una mesa. El dueño arranca el reloj, y quien atiende (o el mismo cliente) pide el cobro con el tiempo exacto. Al final del día, el resumen separa lo cobrado por SALE y el efectivo.

No es otra app: vive en **SALE Cobros** (quien atiende), en el QR del negocio (el cliente) y en **SALE Negocio** (el dueño). Nunca cobra ni guarda datos de quien paga.

<img src="docs/capturas/pasos.png" width="100%" alt="1. Inicias el reloj. 2. SALE manda el cobro. 3. La mesa queda libre.">

## Cómo se usa

<p align="center">
  <img src="docs/capturas/cliente.png" width="30%" alt="Elige tu mesa: Mesa 1, 2 y 3 con su tiempo, su total y el botón Pagar $15.00.">
  &nbsp;
  <img src="docs/capturas/equipo.png" width="30%" alt="Mesas corriendo en SALE Cobros: cada mesa con su tiempo, su total y el botón Cobrar.">
</p>

1. El dueño toca **Iniciar reloj** en la mesa que se ocupa.
2. Al terminar, el cliente escanea el QR y toca **Pagar**, o quien atiende toca **Cobrar** en SALE Cobros. El servidor calcula el total con el tiempo exacto.
3. Cuando SALE confirma el pago, la mesa se cierra sola y queda libre.

Si pagan en efectivo, el dueño toca **Pagó en efectivo** y confirma el total.

## Lo que ve el dueño

<img src="docs/capturas/dueno.png" width="100%" alt="Controla tus mesas: el resumen del día con lo cobrado por SALE y en efectivo, las mesas con su reloj y la tarifa.">

<p align="center">
  <img src="docs/capturas/efectivo.png" width="30%" alt="Una mesa corriendo con la pregunta: te pagaron $15.00 en efectivo, y los botones Confirmar efectivo y Seguir corriendo.">
  &nbsp;
  <img src="docs/capturas/resumen.png" width="60%" alt="Resumen del día con fecha, lo cobrado por SALE, el efectivo, las mesas cerradas y las canceladas.">
</p>

| Qué                 | Cómo                                                                                                           |
| ------------------- | -------------------------------------------------------------------------------------------------------------- |
| **Mesas**           | Agrega hasta 50 mesas activas, con nombre único. Una mesa corriendo no se renombra ni se da de baja.           |
| **Tarifa**          | Precio por hora, fracción (1 a 60 minutos), tolerancia y mínimo.                                               |
| **Reloj**           | Inicia y cancela relojes. Cada turno copia la tarifa al iniciar.                                               |
| **Efectivo**        | Anotas que te pagaron en efectivo; el total se recalcula y tú lo confirmas. **SALE no comprueba el efectivo.** |
| **Resumen del día** | Cobrado con SALE, efectivo, mesas cerradas y canceladas, por día, hora del centro de México.                   |

## Cómo cuenta y cobra

Configura, por ejemplo, **$60 por hora** y una fracción de **15 minutos**. Cada fracción cuesta $15; si pasan 16 minutos, se cobran dos fracciones: **$30**. Siempre se cobra al menos una fracción.

- **El total lo calcula el servidor**, en centavos, con la hora de la base de datos y la tarifa copiada al iniciar: cambiar la tarifa no altera los relojes que ya corren.
- **Proponer un cobro no detiene el reloj.** La mesa se cierra solo cuando llega `payment.paid`; si la propuesta vence, el reloj sigue.
- **Si el dueño marca el cobro como "cobrado fuera de SALE"** en SALE Negocio, la mesa se cierra como efectivo (`payment.closed_outside`).
- **Si llega un pago después de cerrar la mesa**, se marca como pago de más: no suma a lo cobrado y aparece como aviso para devolverlo desde tu cuenta de SALE.
- **El resumen** solo cuenta lo que se hizo con Reloj; no ve lo anotado directamente en SALE.
- **Qué guarda:** mesas, tarifas, turnos, totales propuestos y pagos confirmados. Nada de quien paga.

> [!NOTE]
> Con una cuenta de prueba de SALE se cobra $0.01, pero Reloj guarda y enseña el total real del tiempo.

## Decisiones y límites

- Cada pantalla verifica su pase con SALE en cada solicitud: cliente (`AsCustomer`), equipo (`AsTeam`) y dueño (`AsMerchant`). Sin pase no se ven mesas ni se propone nada.
- Cliente y equipo **solo proponen cobros**. Iniciar o cancelar relojes y anotar efectivo es del dueño; dejar que el equipo lo haga es un siguiente paso posible.
- Las tarifas especiales por horario son un siguiente paso de Reloj.
- [Peticiones para SALE](docs/peticiones-sale.md) y [fricciones con la plantilla](docs/fricciones.md).

## Pruébalo

Necesitas [Docker](https://www.docker.com), [Go 1.27](https://go.dev), [Node 24](https://nodejs.org), [pnpm](https://pnpm.io), `make` y `bash` (en Windows, Git Bash).

1. Clona el repositorio e instala las pruebas:

   ```sh
   cd e2e
   pnpm install
   pnpm exec playwright install chromium
   cd ..
   ```

2. Corre `make dev` y abre http://localhost:8780. En el tablero puedes pagar como cliente, entrar como comercio y ver los eventos que recibe el módulo.

## Comandos

| Comando         | Para qué                                                           |
| --------------- | ------------------------------------------------------------------ |
| `make dev`      | Levanta SALE y Reloj.                                              |
| `make check`    | Revisa formato, errores de Go y tipos del navegador.               |
| `make test`     | Corre las pruebas del servidor.                                    |
| `make conforme` | Revisa el contrato con SALE; necesita `make dev` corriendo.        |
| `make e2e`      | Prueba pagos completos en un navegador.                            |
| `make capturas` | Genera las imágenes del README; necesita `make dev` corriendo.     |
| `make audit`    | Revisa vulnerabilidades conocidas en dependencias.                 |
| `make registro` | Registra el módulo ya publicado con la llave que te dio SALE.      |
| `make publicar` | Publica en Google Cloud con `infra/produccion.env`.                |
| `make secreto`  | Guarda en Google Cloud el secreto que te contestó `make registro`. |
| `make kit`      | Trae la última versión del kit.                                    |
| `make stop`     | Apaga SALE y borra los datos de prueba.                            |

## Siempre al día

Cada día, la acción **actualizar** busca una versión nueva del kit y de SALE. Si las pruebas pasan, la guarda en `main`. Si no pasan, no cambia nada y GitHub avisa.

> [!IMPORTANT]
> Por eso **no se edita `kit/`**: se reemplaza completo.

## Para publicarlo

1. Que pasen `make check`, `make test`, `make e2e` y `make audit`.
2. Pide una **llave de registro** a [sale@crucerlabs.com](mailto:sale@crucerlabs.com). Sirve para un módulo, una vez, y vence a los 30 días. Con ella te da la dirección de SALE y la de sus tres apps. Dile cuál es tu negocio en SALE: es el que podrá probarlo.
3. Publícalo en Google Cloud con [`infra/publicar.sh`](infra/publicar.sh): Cloud Run para el servidor, una Cloud SQL (PostgreSQL 18) compartida por todos tus módulos, con base y usuario propios para cada uno, y Secret Manager para las contraseñas.
   1. Instala [gcloud](https://cloud.google.com/sdk/docs/install) y entra con `gcloud auth login`. Necesitas un proyecto con facturación activa.
   2. Copia `infra/produccion.env.example` como `infra/produccion.env` y pon el ID del proyecto y las cuatro direcciones que te dio SALE.
   3. `make publicar`. La primera vez crea la base compartida (tarda unos 10 minutos); al final te dice la dirección del módulo.
   4. `make registro SALE=<SALE_CORE_URL> DIRECCION=<la dirección del módulo>` y pega la llave: te contesta el **secreto** una sola vez.
   5. `make secreto` y pega ese secreto. **Nunca lo pongas en el repositorio.**

Para cada versión nueva, solo `make publicar`: migra la base antes de cambiar el servidor. Entra como **No verificado**: solo lo ve tu negocio hasta que SALE revisa el código, los datos que guarda y los servicios que usa. Si cambias la ficha después, pide que aprueben la nueva y no quites rutas mientras tanto: [Cambiar la ficha](kit/contract/README.md#cambiar-la-ficha).

## Licencia

[MIT](LICENSE). Hecho a partir de la [plantilla de módulos de SALE](https://github.com/sale-mx/sale-modulo) (MIT). Las imágenes de este README son de las pantallas de este módulo. SALE compilado (`ghcr.io/sale-mx/sale-dev`) es solo para desarrollar y probar módulos; SALE es de sus dueños y este módulo no está afiliado a SALE.
